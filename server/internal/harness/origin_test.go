package harness

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// docs/guides/access.md tells operators to "configure trusted reverse-proxy
// forwarding if TLS terminates at a proxy". The proxy forwards plain HTTP, so
// the Harness sees r.TLS == nil while the browser Origin is https.
func proxiedRequest(origin, forwarded, ssl, site string, tlsState bool) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "http://example.com/api/v1/access/pair/start", strings.NewReader("{}"))
	r.Header.Set("Origin", origin)
	if forwarded != "" {
		r.Header.Set("X-Forwarded-Proto", forwarded)
	}
	if ssl != "" {
		r.Header.Set("X-Forwarded-Ssl", ssl)
	}
	if site != "" {
		r.Header.Set("Sec-Fetch-Site", site)
	}
	if tlsState {
		r.TLS = &tls.ConnectionState{}
	}
	return r
}

func proxiedClientRequest(t *testing.T, target, origin string) *http.Request {
	t.Helper()
	r, err := http.NewRequest(http.MethodPost, target, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	r.Host = "example.com"
	r.Header.Set("Origin", origin)
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-JAgent-Console", "1")
	return r
}

func TestRequestScheme(t *testing.T) {
	for _, tc := range []struct {
		name, forwarded, ssl, want string
		directTLS                  bool
	}{
		{"direct TLS", "", "", "https", true},
		{"direct HTTP", "", "", "http", false},
		{"forwarded https", "https", "", "https", false},
		{"forwarded uppercase", "HTTPS", "", "https", false},
		{"forwarded first token", "https, http", "", "https", false},
		{"forwarded http", "http", "", "http", false},
		{"malformed ignored", "javascript", "", "http", false},
		{"malformed ignored with TLS", "javascript", "", "https", true},
		{"ssl header on", "", "on", "https", false},
		{"ssl header off", "", "off", "http", false},
		{"forwarded beats ssl header", "http", "on", "http", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := proxiedRequest("https://example.com", tc.forwarded, tc.ssl, "", false)
			if tc.directTLS {
				r.TLS = &tls.ConnectionState{}
			}
			if got := requestScheme(r); got != tc.want {
				t.Fatalf("requestScheme = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCSRFOriginBehindTLSProxy(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		name, origin, forwarded, ssl, site, code string
		directTLS                                bool
	}{
		{"proxy same-site", "https://example.com", "https", "", "", "", false},
		{"proxy ssl header same-site", "https://example.com", "", "on", "", "", false},
		{"proxy mismatch scheme", "http://example.com", "https", "", "", "CSRF", false},
		{"proxy mismatch forwarded", "https://example.com", "http", "", "", "CSRF", false},
		{"direct TLS same-site", "https://example.com", "", "", "", "", true},
		{"direct HTTP same-site", "http://example.com", "", "", "", "", false},
		{"cross-site fetch metadata", "https://example.com", "https", "", "cross-site", "CSRF", false},
		{"foreign origin", "https://evil.example", "https", "", "", "CSRF", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := proxiedRequest(tc.origin, tc.forwarded, tc.ssl, tc.site, tc.directTLS)
			err := s.authorize(&request{Request: r, w: httptest.NewRecorder()}, public)
			if tc.code == "" {
				if err != nil {
					t.Fatalf("same-site request was rejected: %v", err)
				}
				return
			}
			var p *problem
			if !errors.As(err, &p) || p.Code != tc.code {
				t.Fatalf("got %v, want 403 %s", err, tc.code)
			}
		})
	}
}

func TestPairEndpointBehindTLSProxy(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Content: "Acknowledged"}}}})
	}))
	defer provider.Close()
	root := t.TempDir()
	db, err := store.Open(t.Context(), "sqlite:"+filepath.Join(root, "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := model.Client{Config: model.Config{BaseURL: provider.URL, Model: "fixture", Window: 128000, Attempts: 1}, HTTP: &http.Client{Timeout: time.Second * 5}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	handler, err := New(ctx, db, client, Source{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer func() { cancel(); server.Close(); handler.Wait() }()

	for _, tc := range []struct{ name, origin, code string }{
		{"same-site https origin", "https://example.com", ""},
		{"foreign https origin", "https://evil.example", "CSRF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := proxiedClientRequest(t, server.URL+"/api/v1/access/pair/start", tc.origin)
			res, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var body struct{ Code string }
			json.NewDecoder(res.Body).Decode(&body)
			if tc.code == "" && res.StatusCode == http.StatusForbidden && body.Code == "CSRF" {
				t.Fatalf("console POST behind a TLS proxy was rejected as cross-origin: %d %s", res.StatusCode, body.Code)
			}
			if tc.code != "" && body.Code != tc.code {
				t.Fatalf("got %d %q, want 403 %s", res.StatusCode, body.Code, tc.code)
			}
		})
	}
}
