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
	var req credential
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil || req.Version != 1 || os.Getenv("JAGENT_OPENAI_API_KEY") != "" {
		return 3
	}
	switch os.Args[2] {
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
	returnCode := 0
	if err := json.NewEncoder(os.Stdout).Encode(credential{1, "dummy-model-token", time.Now().UTC().Add(time.Minute)}); err != nil {
		returnCode = 3
	}
	return returnCode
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

func TestExecCredentialCache(t *testing.T) {
	t.Setenv("JAGENT_OPENAI_API_KEY", "should-not-be-in-child-environment")
	const baseURL = "http://model.example/v1"
	counter := filepath.Join(t.TempDir(), "count")
	source := testExecSource(t, baseURL, 0, "success", counter)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := source.get(t.Context(), baseURL)
			if err != nil || got.BearerToken != "dummy-model-token" {
				t.Errorf("credential fetch failed: %v", err)
			}
		})
	}
	wg.Wait()
	checkCount := func(want string) {
		t.Helper()
		got, err := os.ReadFile(counter)
		if err != nil || string(got) != want {
			t.Fatalf("execution count: %q (%v), want %q", got, err, want)
		}
	}
	checkCount("get\n")
	if _, err := source.get(t.Context(), "http://other.example/v1"); err == nil {
		t.Fatal("credential accepted for a different URL")
	}
	// Simulate reaching the refresh window without sleeping.
	source.mu.Lock()
	source.refreshAt = time.Now().Add(-time.Second)
	source.mu.Unlock()
	if _, err := source.get(t.Context(), baseURL); err != nil {
		t.Fatal(err)
	}
	checkCount("get\nget\n")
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
		t.Fatalf("401 did not invalidate cached credential: %v", err)
	}
}
