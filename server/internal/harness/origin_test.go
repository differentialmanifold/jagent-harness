package harness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestRequestScheme(t *testing.T) {
	proxy := netip.MustParsePrefix("192.0.2.10/32")
	for _, tc := range []struct {
		name                  string
		trusted               netip.Prefix
		peer, transport, want string
		header                []string
	}{
		{"unconfigured", netip.Prefix{}, "192.0.2.10:80", "http", "http", []string{"https"}},
		{"direct TLS", proxy, "192.0.2.11:80", "https", "https", []string{"http"}},
		{"trusted HTTPS", proxy, "192.0.2.10:80", "http", "https", []string{"HTTPS"}},
		{"trusted HTTP", proxy, "192.0.2.10:80", "https", "http", []string{"http"}},
		{"absent", proxy, "192.0.2.10:80", "https", "https", nil},
		{"invalid", proxy, "192.0.2.10:80", "http", "http", []string{"unknown"}},
		{"list", proxy, "192.0.2.10:80", "http", "http", []string{"https, http"}},
		{"repeated", proxy, "192.0.2.10:80", "http", "http", []string{"https", "http"}},
		{"IPv6", netip.MustParsePrefix("::1/128"), "[::1]:80", "http", "https", []string{"https"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Server{trustedProxy: tc.trusted}
			r := httptest.NewRequest("GET", tc.transport+"://console.example/", nil)
			r.RemoteAddr = tc.peer
			r.Header["X-Forwarded-Proto"] = tc.header
			if got := s.requestScheme(r); got != tc.want {
				t.Fatalf("scheme = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAccessBehindTLSProxy(t *testing.T) {
	t.Setenv("JAGENT_TRUSTED_PROXY_CIDR", "192.0.2.10/32")
	db, err := store.Open(t.Context(), "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := New(ctx, db, model.Client{}, Source{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); s.Wait() }()
	call := func(method, path, body, origin, site string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://console.example/api/v1/access/"+path, strings.NewReader(body))
		r.RemoteAddr = "192.0.2.10:1234"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Origin", origin)
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set("X-JAgent-Console", "1")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body.String(), want)
		}
		return w
	}
	const origin = "https://console.example"
	call("POST", "pair/start", "{}", origin, "same-origin", http.StatusOK)
	call("POST", "pair/start", "{}", "https://other.example", "", http.StatusForbidden)
	call("POST", "pair/start", "{}", "http://console.example", "", http.StatusForbidden)
	call("POST", "pair/start", "{}", origin, "cross-site", http.StatusForbidden)

	w := call("GET", "status", "", origin, "", http.StatusOK)
	var status map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status["insecure"] != false {
		t.Fatalf("access status: %s", w.Body.String())
	}

	if _, err := db.Exec("INSERT INTO harness_users(id,name,token_hash,active,created_at) VALUES('u','name','hash',true,0)"); err != nil {
		t.Fatal(err)
	}
	ticket := "test-ticket"
	if _, err := db.Exec("INSERT INTO harness_access(secret_hash,kind,user_id,expires_at) VALUES($1,'ticket','u',$2)", store.Hash(ticket), now()+60000); err != nil {
		t.Fatal(err)
	}
	w = call("POST", "exchange", `{"ticket":"test-ticket"}`, origin, "", http.StatusOK)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "jagent_session" || !cookies[0].Secure {
		t.Fatal("expected a secure session cookie")
	}
}
