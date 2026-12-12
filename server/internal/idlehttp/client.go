// Package idlehttp bounds network stalls without limiting the duration of a stream.
package idlehttp

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"
)

type transport struct {
	*http.Transport
	connect, idle time.Duration
}

// New keeps the base client's redirect policy and TLS settings. Matching
// profiles share the transport and its connection pool.
func New(base *http.Client, connect, idle time.Duration) *http.Client {
	if base == nil {
		base = http.DefaultClient
	}
	if idle <= 0 {
		return base
	}
	var tr *http.Transport
	switch t := base.Transport.(type) {
	case *transport:
		if t.connect == connect && t.idle == idle && base.Timeout == 0 {
			return base
		}
		tr = t.Transport.Clone()
	case *http.Transport:
		tr = t.Clone()
	default:
		tr = http.DefaultTransport.(*http.Transport).Clone()
	}
	dialer := &net.Dialer{Timeout: connect, KeepAlive: 30 * time.Second}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &idleConn{conn, idle}, nil
	}
	tr.DialTLSContext, tr.DialTLS = nil, nil
	tr.TLSHandshakeTimeout = connect
	tr.ResponseHeaderTimeout = idle
	return &http.Client{Transport: &transport{tr, connect, idle}, CheckRedirect: base.CheckRedirect, Jar: base.Jar}
}

func Timeout(client *http.Client) time.Duration {
	if client == nil {
		return 0
	}
	if t, ok := client.Transport.(*transport); ok {
		return t.idle
	}
	return client.Timeout
}

type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c *idleConn) Write(p []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(c.idle)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

// Limit each response separately, including error bodies. A connection-wide
// read deadline would let unrelated HTTP/2 streams keep a stalled one alive.
func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	resp, err := t.Transport.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel(err)
		return nil, err
	}
	resp.Body = &body{ReadCloser: resp.Body, ctx: ctx, cancel: cancel, idle: t.idle}
	return resp, nil
}

type TimeoutError struct{ idle time.Duration }

func (e *TimeoutError) Error() string { return "response idle timeout after " + e.idle.String() }
func (*TimeoutError) Timeout() bool   { return true }
func (*TimeoutError) Temporary() bool { return true }

type body struct {
	io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	idle   time.Duration
}

func (b *body) Read(p []byte) (int, error) {
	if err := context.Cause(b.ctx); err != nil {
		return 0, err
	}
	// Cancel the request to unblock the transport even for compressed bodies.
	// Time spent processing a chunk is outside the next read's idle window.
	timer := time.AfterFunc(b.idle, func() { b.cancel(&TimeoutError{b.idle}) })
	n, err := b.ReadCloser.Read(p)
	if !timer.Stop() {
		<-b.ctx.Done()
	}
	if cause := context.Cause(b.ctx); cause != nil {
		return n, cause
	}
	return n, err
}
func (b *body) Close() error {
	defer b.cancel(nil)
	return b.ReadCloser.Close()
}
