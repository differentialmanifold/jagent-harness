package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) >= 3 && os.Args[1] == "get" {
		os.Exit(credentialTestPlugin())
	}
	os.Exit(m.Run())
}

func credentialTestPlugin() int {
	req, err := io.ReadAll(os.Stdin)
	if err != nil || strings.TrimSpace(string(req)) != `{"version":1}` || os.Getenv("JAGENT_OPENAI_API_KEY") != "" {
		return 3
	}
	switch os.Args[2] {
	case "response":
		raw, err := os.ReadFile(os.Args[3])
		if err != nil {
			return 3
		}
		_, err = os.Stdout.Write(raw)
		if err != nil {
			return 3
		}
		return 0
	case "hang":
		time.Sleep(10 * time.Second)
		return 3
	case "oversize":
		fmt.Print(strings.Repeat("redact-me", 5000))
		return 0
	case "failure":
		fmt.Fprint(os.Stderr, "redact-me")
		return 3
	case "malformed":
		fmt.Print("redact-me")
		return 0
	case "bad-version":
		fmt.Print(`{"version":2,"bearerToken":"redact-me"}`)
		return 0
	case "expired":
		fmt.Print(`{"version":1,"bearerToken":"redact-me","expiresAt":"2000-01-01T00:00:00Z"}`)
		return 0
	}
	if len(os.Args) == 4 {
		f, err := os.OpenFile(os.Args[3], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return 3
		}
		_, err = f.WriteString("get\n")
		f.Close()
		if err != nil {
			return 3
		}
	}
	fmt.Printf(`{"version":1,"bearerToken":"dummy-model-token","expiresAt":%q}`, time.Now().UTC().Add(time.Minute).Format(time.RFC3339))
	return 0
}

func testExecSource(t *testing.T, baseURL string, timeout time.Duration, args ...string) *ExecCredentialSource {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	source, err := NewExecCredentialSource(baseURL, exe, args, timeout)
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func TestExecCredentialPerConcurrentRequest(t *testing.T) {
	t.Setenv("JAGENT_OPENAI_API_KEY", "should-not-be-in-child-environment")
	const baseURL = "http://model.example/v1"
	counter := filepath.Join(t.TempDir(), "count")
	source := testExecSource(t, baseURL, 0, "success", counter)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := source.get(t.Context(), baseURL)
			if err != nil || got != "dummy-model-token" {
				t.Errorf("credential fetch failed: %v", err)
			}
		})
	}
	wg.Wait()
	for _, other := range []string{"http://other.example/v1", baseURL + "/other"} {
		if _, err := source.get(t.Context(), other); err == nil {
			t.Fatal("credential accepted for a different URL")
		}
	}
	if _, err := source.get(t.Context(), baseURL+"/"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(counter); err != nil || string(got) != strings.Repeat("get\n", 9) {
		t.Fatalf("expected nine successful plugin invocations, got %q (%v)", got, err)
	}
}

func TestExecCredentialFailure(t *testing.T) {
	const baseURL = "https://model.example/v1"
	for _, reason := range []string{"failure", "oversize", "malformed", "expired", "bad-version"} {
		t.Run(reason, func(t *testing.T) {
			source := testExecSource(t, baseURL, 5*time.Second, reason)
			_, err := source.get(t.Context(), baseURL)
			if err == nil || strings.Contains(err.Error(), "redact-me") {
				t.Fatalf("expected sanitized error: %v", err)
			}
		})
	}
	source := testExecSource(t, baseURL, 50*time.Millisecond, "hang")
	if _, err := source.get(t.Context(), baseURL); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("configured deadline: %v", err)
	}
	source = testExecSource(t, baseURL, 0, "hang")
	ctx, cancel := context.WithCancel(t.Context())
	timer := time.AfterFunc(50*time.Millisecond, cancel)
	defer timer.Stop()
	defer cancel()
	if _, err := source.get(ctx, baseURL); !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation with no timeout: %v", err)
	}
}

type credentialTransport func(*http.Request) (*http.Response, error)

func (f credentialTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestClientCredentialModes(t *testing.T) {
	const baseURL = "http://model.example/v1"
	count := 0
	want := "Bearer configured-key"
	status := http.StatusOK
	client := Client{
		Config: Config{BaseURL: baseURL, Key: "configured-key", Attempts: 3},
		HTTP: &http.Client{Transport: credentialTransport(func(req *http.Request) (*http.Response, error) {
			count++
			if got := req.Header.Get("Authorization"); got != want {
				t.Errorf("unexpected authorization header")
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"}}]}`))}, nil
		})},
	}
	call := func() error {
		_, err := client.Complete(t.Context(), nil, nil, func(string, string) {})
		return err
	}
	if err := call(); err != nil {
		t.Fatal(err)
	}
	client.Config.UseExecCredential = true
	client.ExecAuth = testExecSource(t, baseURL, 0, "failure")
	if err := call(); err == nil || count != 1 {
		t.Fatalf("exec failure must not use the static key: calls=%d, err=%v", count, err)
	}
	counter := filepath.Join(t.TempDir(), "count")
	client.ExecAuth = testExecSource(t, baseURL, 0, "success", counter)
	want = "Bearer dummy-model-token"
	status = http.StatusUnauthorized
	if err := call(); err == nil || count != 2 {
		t.Fatalf("401 must not be retried: calls=%d, err=%v", count, err)
	}
	status = http.StatusOK
	if err := call(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(counter); err != nil || string(got) != "get\nget\n" {
		t.Fatalf("expected a fresh get for each request: %v", err)
	}
}

func TestCredentialRotationOnRetryAndProbeRedaction(t *testing.T) {
	const baseURL = "http://model.example/v1"
	path := filepath.Join(t.TempDir(), "response")
	writeToken := func(token string) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"version": 1, "bearerToken": token})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeToken("first-key")
	client := Client{
		Config:   Config{BaseURL: baseURL, UseExecCredential: true, Attempts: 2},
		ExecAuth: testExecSource(t, baseURL, 0, "response", path),
	}
	calls := 0
	client.HTTP = &http.Client{Transport: credentialTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}}
		switch calls {
		case 1:
			if req.Header.Get("Authorization") != "Bearer first-key" {
				t.Error("first request did not use the initial key")
			}
			writeToken("next-key")
			resp.StatusCode = http.StatusServiceUnavailable
			resp.Body = http.NoBody
		case 2:
			if req.Header.Get("Authorization") != "Bearer next-key" {
				t.Error("retry did not fetch the rotated key")
			}
			resp.Header.Set("Content-Type", "text/event-stream")
			resp.Body = io.NopCloser(strings.NewReader("data: " + `{"choices":[{"delta":{"content":"hello next-"}}]}` + "\n\ndata: " + `{"choices":[{"delta":{"content":"key"}}]}` + "\n\ndata: [DONE]\n"))
		case 3:
			if len(req.Header.Values("Authorization")) != 0 {
				t.Error("explicit empty token must omit Authorization")
			}
			resp.Body = io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"anonymous"}}]}`))
		case 4:
			resp.Body = io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":[{"text":"key<&>"}]}}]}`))
		default:
			t.Fatal("unexpected HTTP attempt")
		}
		return resp, nil
	})}
	if reply, err := client.TestConnection(t.Context()); err != nil || reply != "hello [redacted]" {
		t.Fatalf("unexpected probe reply or error (err=%v)", err)
	}
	writeToken("")
	if reply, err := client.TestConnection(t.Context()); err != nil || reply != "anonymous" {
		t.Fatalf("anonymous probe failed: %v", err)
	}
	writeToken("key<&>")
	if reply, err := client.TestConnection(t.Context()); err != nil || reply != `[{"text":"[redacted]"}]` {
		t.Fatalf("structured probe reply did not mask the key: %v", err)
	}
	for _, raw := range []string{`{"version":1}`, `{"version":1,"bearerToken":null}`, `{"version":1,"bearerToken":"bad\r\nvalue"}`} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := client.TestConnection(t.Context()); err == nil {
			t.Fatal("expected invalid response to abort before sending HTTP")
		}
	}
}
