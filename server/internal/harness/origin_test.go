package harness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestRequestScheme(t *testing.T) {
	for _, tc := range []struct {
		name, transport, want string
		header                []string
	}{
		{"direct HTTP", "http", "http", nil},
		{"direct HTTPS", "https", "https", nil},
		{"forwarded HTTPS", "http", "https", []string{"HTTPS"}},
		{"forwarded HTTP", "https", "http", []string{"http"}},
		{"invalid", "https", "https", []string{"unknown"}},
		{"list", "http", "http", []string{"https, http"}},
		{"repeated", "http", "http", []string{"https", "http"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", tc.transport+"://console.example/", nil)
			r.Header["X-Forwarded-Proto"] = tc.header
			if got := requestScheme(r); got != tc.want {
				t.Fatalf("scheme = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAccessBehindTLSProxy(t *testing.T) {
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
		r := httptest.NewRequest(method, "http://console.example/api/v1/"+path, strings.NewReader(body))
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
	const preview = `{"name":"Desk","runnerType":"desktop","tools":["read"]}`
	const origin = "https://console.example"
	call("POST", "devices/pair/start", preview, origin, "same-origin", http.StatusOK)
	call("POST", "devices/pair/start", preview, "https://other.example", "", http.StatusForbidden)
	call("POST", "devices/pair/start", preview, "http://console.example", "", http.StatusForbidden)
	call("POST", "devices/pair/start", preview, origin, "cross-site", http.StatusForbidden)

	w := call("GET", "access/status", "", origin, "", http.StatusOK)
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
	w = call("POST", "access/exchange", `{"ticket":"test-ticket"}`, origin, "", http.StatusOK)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "jagent_session" || !cookies[0].Secure {
		t.Fatal("expected a secure session cookie")
	}
}
