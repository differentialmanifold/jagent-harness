package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type authFixture struct {
	s      *Server
	server *httptest.Server
	db     *sql.DB
	token  string
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()
	return newAuthFixtureWithModel(t, model.Client{})
}

func newAuthFixtureWithModel(t *testing.T, client model.Client) *authFixture {
	t.Helper()
	db, err := store.Open(t.Context(), "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	const token = "test-user-token"
	if _, err = db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','Local',true,$1,0)", store.Hash(token)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	s, err := New(ctx, db, client, Source{})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	server := httptest.NewServer(s)
	t.Cleanup(func() { cancel(); server.Close(); s.Wait() })
	return &authFixture{s: s, server: server, db: db, token: token}
}

func (f *authFixture) call(t *testing.T, method, path string, headers map[string]string, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, f.server.URL+"/api/v1/"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	res, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, out
}

func (f *authFixture) bearer(t *testing.T, method, path, body string) (int, []byte) {
	t.Helper()
	return f.call(t, method, path, map[string]string{"Authorization": "Bearer " + f.token}, body)
}

func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var p problem
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return p.Code
}

func TestPersonalTokenMainbotOnly(t *testing.T) {
	f := newAuthFixture(t)
	// A second user proves that listing and alias resolution stay owner-scoped.
	if _, err := f.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('other','Other',true,$1,0)", store.Hash("other-user-token")); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ensureMain(t.Context(), "other"); err != nil {
		t.Fatal(err)
	}
	other := agentProfile{ID: "agent_other", Name: "Other", Disabled: []string{}, Enabled: true}
	if _, err := f.db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES('other','agent_other',1,$1,true)", jsonString(other)); err != nil {
		t.Fatal(err)
	}
	if err := store.Transaction(t.Context(), f.db, func(tx *sql.Tx) error {
		_, err := newConversation(t.Context(), tx, "other", mainbot, "Other private chat")
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// The listing is read-only and includes only the caller's agents.
	status, body := f.bearer(t, "GET", "personal/agents", "")
	if status != http.StatusOK {
		t.Fatalf("listing: %d %s", status, body)
	}
	var agents []agentProfile
	if err := json.Unmarshal(body, &agents); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, a := range agents {
		ids[a.ID] = true
	}
	if !ids[mainbot] {
		t.Fatalf("listing missing %s: %s", mainbot, body)
	}
	if ids["agent_other"] {
		t.Fatalf("listing leaked another user's agent: %s", body)
	}
	if status, _ = f.call(t, "HEAD", "personal/agents", map[string]string{"Authorization": "Bearer " + f.token}, ""); status != http.StatusOK {
		t.Fatalf("HEAD listing: %d", status)
	}

	// The canonical path and the mainbot alias behave identically.
	status, canonical := f.bearer(t, "GET", "personal/agents/agent_mainbot/conversations", "")
	if status != http.StatusOK {
		t.Fatalf("canonical conversations: %d %s", status, canonical)
	}
	status, alias := f.bearer(t, "GET", "personal/agents/mainbot/conversations", "")
	if status != http.StatusOK {
		t.Fatalf("alias conversations: %d %s", status, alias)
	}
	if string(canonical) != string(alias) {
		t.Fatalf("alias differs from canonical path: %s vs %s", alias, canonical)
	}
	if strings.Contains(string(alias), "Other private chat") {
		t.Fatalf("alias resolved another user's agent: %s", alias)
	}
	if status, skill := f.bearer(t, "GET", "personal/agents/mainbot/skill?path=skills/jagent-help/SKILL.md", ""); status != http.StatusOK {
		t.Fatalf("alias skill route: %d %s", status, skill)
	}

	// Any other agent id, and mutations of the listing, stay mainbot-only.
	if status, body = f.bearer(t, "GET", "personal/agents/agent_other/conversations", ""); status != http.StatusForbidden || errorCode(t, body) != "MAINBOT_ONLY" {
		t.Fatalf("other agent: %d %s", status, body)
	}
	if status, body = f.bearer(t, "POST", "personal/agents", `{"id":"agent_mainbot"}`); status != http.StatusForbidden || errorCode(t, body) != "MAINBOT_ONLY" {
		t.Fatalf("mutate listing: %d %s", status, body)
	}

	// Without credentials the personal API is still closed.
	if status, body = f.call(t, "GET", "personal/agents", nil, ""); status != http.StatusUnauthorized || errorCode(t, body) != "UNAUTHORIZED" {
		t.Fatalf("anonymous: %d %s", status, body)
	}
}

type accessStatus struct {
	Authenticated bool        `json:"authenticated"`
	MainbotOnline bool        `json:"mainbotOnline"`
	Insecure      bool        `json:"insecure"`
	User          *store.User `json:"user"`
}

func decodeStatus(t *testing.T, body []byte) accessStatus {
	t.Helper()
	var v accessStatus
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return v
}

func TestAccessStatusCredentials(t *testing.T) {
	f := newAuthFixture(t)
	// A recent Runner heartbeat makes mainbot online.
	if _, err := f.db.Exec("INSERT INTO harness_devices(owner,id,secret_hash,descriptor,last_seen,hidden) VALUES('local','runner-1','secret','{}',$1,false)", now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO harness_mainbot(owner,device_id) VALUES('local','runner-1')"); err != nil {
		t.Fatal(err)
	}

	status, body := f.call(t, "GET", "access/status", map[string]string{"Authorization": "Bearer " + f.token}, "")
	if status != http.StatusOK {
		t.Fatalf("bearer status: %d %s", status, body)
	}
	if v := decodeStatus(t, body); !v.Authenticated || !v.MainbotOnline || v.User == nil || v.User.ID != "local" || v.User.Name != "Local" {
		t.Fatalf("bearer status: %s", body)
	}

	status, body = f.call(t, "GET", "access/status", map[string]string{"Authorization": "Bearer invalid-token"}, "")
	if status != http.StatusOK || decodeStatus(t, body).Authenticated {
		t.Fatalf("invalid bearer status: %d %s", status, body)
	}

	const secret = "browser-session-secret"
	if _, err := f.db.Exec("INSERT INTO harness_access(secret_hash,kind,user_id,credential_hash,expires_at) VALUES($1,'browser','local',NULL,$2)", store.Hash(secret), now()+60000); err != nil {
		t.Fatal(err)
	}
	status, body = f.call(t, "GET", "access/status", map[string]string{"Cookie": "jagent_session=" + secret}, "")
	if status != http.StatusOK {
		t.Fatalf("cookie status: %d %s", status, body)
	}
	if v := decodeStatus(t, body); !v.Authenticated || !v.MainbotOnline || v.User == nil || v.User.ID != "local" {
		t.Fatalf("cookie status: %s", body)
	}

	// Explicit Bearer credentials select the same identity for status and business endpoints.
	if _, err := f.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('second','Second',true,$1,0)", store.Hash("second-token")); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Cookie": "jagent_session=" + secret, "Authorization": "Bearer second-token"}
	status, body = f.call(t, "GET", "access/status", headers, "")
	v := decodeStatus(t, body)
	if status != http.StatusOK || v.User == nil || v.User.ID != "second" || v.MainbotOnline {
		t.Fatalf("mixed credentials: %d %s", status, body)
	}
	headers["Authorization"] = "Bearer invalid-token"
	status, body = f.call(t, "GET", "access/status", headers, "")
	v = decodeStatus(t, body)
	if status != http.StatusOK || v.Authenticated || v.User != nil {
		t.Fatalf("invalid explicit token: %d %s", status, body)
	}
	status, body = f.call(t, "GET", "personal/agents", headers, "")
	if status != http.StatusUnauthorized {
		t.Fatalf("invalid explicit token on protected route: %d", status)
	}

	status, body = f.call(t, "GET", "access/status", nil, "")
	if status != http.StatusOK || decodeStatus(t, body).Authenticated {
		t.Fatalf("anonymous status: %d %s", status, body)
	}

	// CSRF protection for public mutations is unchanged.
	if status, body = f.call(t, "POST", "devices/pair/start", map[string]string{"Origin": "https://evil.example", "X-JAgent-Console": "1"}, "{}"); status != http.StatusForbidden || errorCode(t, body) != "CSRF" {
		t.Fatalf("cross-site POST: %d %s", status, body)
	}
}
