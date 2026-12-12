package model

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"
)

// NewHTTPClient returns an HTTP client for model calls.
//
// idle limits dialing, each write, waiting for response headers, and each
// read of the response body. A streamed body may take longer than idle while
// bytes continue to arrive. The returned client's Timeout is zero: that field
// is a deadline for the whole exchange, including a body that is still
// making progress.
//
// An idle value of zero or less keeps base's Timeout and Transport, so a
// caller can still impose a total deadline. CheckRedirect is always copied
// from base. A nil base is treated as an empty client.
func NewHTTPClient(idle time.Duration, base *http.Client) *http.Client {
	if base == nil {
		base = &http.Client{}
	}
	if idle <= 0 {
		return &http.Client{Timeout: base.Timeout, Transport: base.Transport, CheckRedirect: base.CheckRedirect}
	}
	transport := cloneTransport(base)
	dialer := &net.Dialer{Timeout: idle, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &idleConn{Conn: conn, idle: idle}, nil
	}
	// A custom TLS dialer would skip DialContext and its write deadline.
	transport.Dial = nil
	transport.DialTLS = nil
	transport.DialTLSContext = nil
	transport.ResponseHeaderTimeout = idle
	return &http.Client{Transport: &idleTransport{Transport: transport, idle: idle}, CheckRedirect: base.CheckRedirect}
}

// ConfiguredTimeout reports the duration selected for a model call.
// Clients from NewHTTPClient report that idle limit. Other clients report
// Client.Timeout, which is an overall deadline.
func ConfiguredTimeout(client *http.Client) time.Duration {
	if client == nil {
		return 0
	}
	if transport, ok := client.Transport.(*idleTransport); ok && transport != nil {
		return transport.idle
	}
	return client.Timeout
}

func cloneTransport(base *http.Client) *http.Transport {
	if base != nil {
		switch transport := base.Transport.(type) {
		case *idleTransport:
			if transport != nil && transport.Transport != nil {
				return transport.Transport.Clone()
			}
		case *http.Transport:
			if transport != nil {
				return transport.Clone()
			}
		}
	}
	if transport, ok := http.DefaultTransport.(*http.Transport); ok && transport != nil {
		return transport.Clone()
	}
	return &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true}
}

// idleTransport records the configured idle limit. The value is not
// http.Client.Timeout, so a long response is not canceled while it progresses.
type idleTransport struct {
	*http.Transport
	idle time.Duration
}

// idleConn applies the idle limit to each write. Response reads are limited
// separately, on the body, so connection-level frames do not count as
// progress of a stalled stream.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c *idleConn) Write(p []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(c.idle)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

func withIdleTimeout(body io.ReadCloser, client *http.Client, ctx context.Context) io.ReadCloser {
	if body == nil || client == nil {
		return body
	}
	transport, ok := client.Transport.(*idleTransport)
	if !ok || transport == nil || transport.idle <= 0 {
		return body
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return &idleBody{body: body, idle: transport.idle, ctx: ctx}
}

// idleTimeoutError is a stalled read of a model response body.
// It is a net.Error timeout and does not match context.DeadlineExceeded.
type idleTimeoutError struct {
	idle time.Duration
}

func (e *idleTimeoutError) Error() string {
	return "model response idle timeout after " + e.idle.String()
}
func (e *idleTimeoutError) Timeout() bool   { return true }
func (e *idleTimeoutError) Temporary() bool { return true }

var _ net.Error = (*idleTimeoutError)(nil)

type idleBody struct {
	body io.ReadCloser
	idle time.Duration
	ctx  context.Context
}

type idleRead struct {
	n   int
	err error
}

func (b *idleBody) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	done := make(chan idleRead, 1)
	go func() {
		n, err := b.body.Read(p)
		done <- idleRead{n, err}
	}()
	timer := time.NewTimer(b.idle)
	defer timer.Stop()
	select {
	case <-b.ctx.Done():
		_ = b.body.Close()
		result := <-done
		if result.n > 0 {
			return result.n, nil
		}
		return 0, b.ctx.Err()
	case <-timer.C:
		if err := b.ctx.Err(); err != nil {
			_ = b.body.Close()
			<-done
			return 0, err
		}
		_ = b.body.Close()
		result := <-done
		if result.n > 0 {
			return result.n, result.err
		}
		return 0, &idleTimeoutError{idle: b.idle}
	case result := <-done:
		if result.n == 0 {
			if err := b.ctx.Err(); err != nil {
				return 0, err
			}
		}
		return result.n, result.err
	}
}

func (b *idleBody) Close() error { return b.body.Close() }
