package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/idlehttp"
)

func TestRetryAfter(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for value, want := range map[string]time.Duration{
		"90": 90 * time.Second,
		now.Add(time.Hour).Format(http.TimeFormat):    time.Hour,
		now.Add(-time.Minute).Format(http.TimeFormat): 0,
		"-1": 0, "invalid": 0, "": 0,
	} {
		if got := retryAfter(value, now); got != want {
			t.Errorf("Retry-After %q: got %s, want %s", value, got, want)
		}
	}
}

func TestRateLimitPreservesHTTPStatus(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   time.Duration
		calls  int32
	}{{"3600", time.Hour, 1}, {"", 0, 3}} {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", tc.header)
			http.Error(w, "private provider details", http.StatusTooManyRequests)
		}))
		client := idleModelClient(server.URL, time.Second, 3)
		client.Config.MaxDelay = time.Second
		_, err := client.Complete(t.Context(), nil, nil, func(string, string) {})
		server.Close()
		var limit *RateLimitError
		var status HTTPError
		if !errors.As(err, &limit) || limit.RetryAfter != tc.want || !errors.As(err, &status) || status != 429 ||
			err.Error() != "model returned HTTP 429" || calls.Load() != tc.calls {
			t.Errorf("Retry-After %q: limit=%#v status=%d calls=%d err=%v", tc.header, limit, status, calls.Load(), err)
		}
	}
}

func TestHTTPClientIdleTimeout(t *testing.T) {
	const idle = time.Second
	messages := []Message{{Role: "user", Content: "ping"}}

	t.Run("progressing stream", func(t *testing.T) {
		const gap = 100 * time.Millisecond
		pieces := make([]string, 14)
		for i := range pieces {
			pieces[i] = fmt.Sprintf("w%d", i)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			for i, piece := range pieces {
				writeSSE(w, contentEvent(piece))
				if i != len(pieces)-1 {
					time.Sleep(gap)
				}
			}
			writeSSE(w, `{"choices":[{"finish_reason":"stop"}]}`)
			writeSSE(w, `[DONE]`)
		}))
		defer server.Close()
		client := idleModelClient(server.URL, idle, 1)
		if client.HTTP.Timeout != 0 || ConfiguredTimeout(client.HTTP) != idle {
			t.Fatalf("timeout=%s configured=%s", client.HTTP.Timeout, ConfiguredTimeout(client.HTTP))
		}
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		start := time.Now()
		reply, err := client.Complete(ctx, messages, nil, func(string, string) {})
		elapsed := time.Since(start)
		got, _ := reply.Message.Content.(string)
		if err != nil || got != strings.Join(pieces, "") {
			t.Fatalf("progress after %s: %q %v", elapsed, got, err)
		}
		if elapsed <= idle {
			t.Fatalf("stream finished in %s, within the idle limit %s", elapsed, idle)
		}
	})

	t.Run("stalled body", func(t *testing.T) {
		var hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			writeSSE(w, contentEvent("partial"))
			<-r.Context().Done()
		}))
		defer server.Close()
		client := idleModelClient(server.URL, idle, 3)
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		start := time.Now()
		_, err := client.Complete(ctx, messages, nil, func(string, string) {})
		elapsed := time.Since(start)
		var idleErr *idlehttp.TimeoutError
		if !errors.As(err, &idleErr) || !netTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stalled body after %s: %v", elapsed, err)
		}
		if elapsed < idle/2 || elapsed > 5*idle {
			t.Fatalf("stalled body returned in %s, idle limit %s", elapsed, idle)
		}
		if hits.Load() != 1 {
			t.Fatalf("body timeout was retried %d times", hits.Load())
		}
	})

	t.Run("stalled headers", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		defer server.Close()
		client := idleModelClient(server.URL, idle, 1)
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		start := time.Now()
		_, err := client.Complete(ctx, messages, nil, func(string, string) {})
		elapsed := time.Since(start)
		if !netTimeout(err) || errors.As(err, new(*idlehttp.TimeoutError)) {
			t.Fatalf("stalled headers after %s: %v", elapsed, err)
		}
		if elapsed < idle/2 || elapsed > 5*idle {
			t.Fatalf("stalled headers returned in %s, idle limit %s", elapsed, idle)
		}
	})

	t.Run("caller cancel", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			for i := 0; r.Context().Err() == nil; i++ {
				writeSSE(w, contentEvent(fmt.Sprintf("c%d", i)))
				timer := time.NewTimer(30 * time.Millisecond)
				select {
				case <-r.Context().Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}))
		defer server.Close()
		client := idleModelClient(server.URL, 10*time.Second, 1)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(200*time.Millisecond, cancel)
		start := time.Now()
		_, err := client.Complete(ctx, messages, nil, func(string, string) {})
		elapsed := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel after %s: %v", elapsed, err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("cancellation took %s", elapsed)
		}
	})

	t.Run("json", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
		}))
		defer server.Close()
		client := idleModelClient(server.URL, idle, 1)
		reply, err := client.Complete(t.Context(), messages, nil, func(string, string) {})
		if err != nil || reply.Message.Content != "ok" {
			t.Fatalf("%v %#v", err, reply.Message.Content)
		}
	})
}

func TestConfiguredTimeout(t *testing.T) {
	base := &http.Client{Timeout: 3 * time.Second, Transport: http.DefaultTransport}
	preserved := NewHTTPClient(0, base)
	if preserved.Timeout != 3*time.Second || preserved.Transport != http.DefaultTransport || ConfiguredTimeout(preserved) != 3*time.Second {
		t.Fatalf("zero idle did not preserve the client: timeout=%s configured=%s", preserved.Timeout, ConfiguredTimeout(preserved))
	}
	redirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	idle := NewHTTPClient(2*time.Second, &http.Client{Timeout: 9 * time.Second, CheckRedirect: redirect})
	if idle.Timeout != 0 || ConfiguredTimeout(idle) != 2*time.Second {
		t.Fatalf("idle client timeout=%s configured=%s", idle.Timeout, ConfiguredTimeout(idle))
	}
	req, err := http.NewRequest(http.MethodGet, "http://example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = idle.CheckRedirect(req, nil); err != http.ErrUseLastResponse {
		t.Fatalf("redirect policy: %v", err)
	}
	if ConfiguredTimeout(nil) != 0 {
		t.Fatal("nil client has a timeout")
	}
}

func idleModelClient(baseURL string, idle time.Duration, attempts int) Client {
	return Client{
		Config: Config{BaseURL: baseURL, Model: "fixture", Attempts: attempts, Stream: true},
		HTTP:   NewHTTPClient(idle, nil),
	}
}

func contentEvent(text string) string {
	return fmt.Sprintf(`{"choices":[{"delta":{"content":%q}}]}`, text)
}

func writeSSE(w http.ResponseWriter, data string) {
	fmt.Fprintf(w, "data: %s\n\n", data)
	w.(http.Flusher).Flush()
}

func netTimeout(err error) bool {
	var timeout net.Error
	return errors.As(err, &timeout) && timeout.Timeout()
}

func TestStreamEventsAndToolIdentity(t *testing.T) {
	body := strings.Join([]string{
		`data: {"choices":[`,
		`data: {"delta":{"tool_calls":[{"id":"one","function":{"name":"first","arguments":"{"}},{"id":"two","function":{"name":"second","arguments":{"value":2}}}]}}]}`,
		"",
		`data: {"choices":[{"delta":{"tool_calls":[{"id":"one","index":0,"function":{"arguments":"}"}}]}}]}`,
		"",
		"data: [DONE]",
	}, "\n")
	reply, err := readStream(strings.NewReader(body), func(string, string) {})
	calls := reply.Message.Calls
	if err != nil || len(calls) != 2 || calls[0].ID != "one" || calls[0].Function.Arguments != "{}" || calls[1].Function.Arguments != `{"value":2}` {
		t.Fatalf("reconstructed tool calls: %+v %v", calls, err)
	}
	for _, bad := range []string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a"},{"index":0,"id":"b"}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"id":"a"},{"id":"b"},{"function":{"arguments":"{}"}}]}}]}`,
		"event: error\ndata: {}",
	} {
		if _, err = readStream(strings.NewReader(bad+"\n\ndata: [DONE]\n\n"), func(string, string) {}); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestStalledErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusBadRequest)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	client := idleModelClient(server.URL, 300*time.Millisecond, 1)
	_, err := client.Complete(ctx, nil, nil, func(string, string) {})
	if !errors.As(err, new(*idlehttp.TimeoutError)) {
		t.Fatalf("error body: %v", err)
	}
}
