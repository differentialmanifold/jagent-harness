package harness

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (d deviceTest) signIn(path string, body obj) map[string]string {
	d.t.Helper()
	res, err := d.server.Client().Post(d.server.URL+"/api/v1/"+path, "application/json", strings.NewReader(jsonString(body)))
	if err != nil {
		d.t.Fatal(err)
	}
	defer res.Body.Close()
	cookies := res.Cookies()
	if res.StatusCode != 200 || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		d.t.Fatalf("expected a login cookie, got %s", res.Status)
	}
	return map[string]string{"Cookie": cookies[0].Name + "=" + cookies[0].Value}
}

func (d deviceTest) loginClaim(reviewer map[string]string, account, id string) obj {
	d.t.Helper()
	start := d.request("POST", "pairings/start", nil, obj{"purpose": "LOGIN", "name": "Web browser"}, 200)
	review := obj{"code": start["code"], "user": account}
	info := d.request("POST", "pairings/info", reviewer, review, 200)
	if info["user"].(map[string]any)["userId"] != id || info["purpose"] != "LOGIN" || info["claim"] != nil {
		d.t.Fatal(info)
	}
	review["id"], review["userId"], review["purpose"] = info["id"], id, "DEVICE"
	d.request("POST", "pairings/approve", reviewer, review, 410)
	review["purpose"] = "LOGIN"
	d.request("POST", "pairings/approve", reviewer, review, 200)
	d.request("POST", "pairings/finish", nil, obj{"claim": start["code"], "userId": id, "purpose": "LOGIN"}, 410)
	return obj{"claim": start["claim"], "userId": id, "purpose": "LOGIN"}
}

func TestLoginPairingAuthority(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	d.s.SetAdminToken("operator")
	admin := map[string]string{"Authorization": "Admin operator"}
	local := d.browser("local")
	for _, headers := range []map[string]string{nil, local, {"Authorization": "Admin wrong"}, {"Authorization": "Bearer " + d.token}} {
		d.request("GET", "admin/users", headers, nil, 401)
	}
	d.request("GET", "devices", admin, nil, 401)
	d.request("POST", "pairings/info", local, obj{"code": "ABCD-EFGH", "user": "alice"}, 401)
	d.request("POST", "pairings/info", map[string]string{"Authorization": "Bearer " + d.token}, obj{}, 401)

	claim := d.loginClaim(admin, "", "local")
	d.request("POST", "pairings/finish", nil, obj{"claim": claim["claim"], "purpose": "LOGIN", "userId": "other"}, 410)
	d.request("POST", "pairings/finish", nil, obj{"claim": claim["claim"], "purpose": "DEVICE", "userId": "local", "device": testDescriptor("desk")}, 410)
	first := d.signIn("pairings/finish", claim)
	d.request("POST", "pairings/finish", nil, claim, 410)
	second := d.signIn("pairings/finish", d.loginClaim(first, "", "local"))
	setup := obj{"username": "owner", "password": "first long passphrase"}
	d.request("POST", "access/setup", second, setup, 403)
	d.request("POST", "access/setup", first, setup, 200)
	d.request("POST", "access/setup", first, setup, 403)
	d.request("GET", "access/sessions", second, nil, 401)
	d.request("GET", "access/sessions", first, nil, 200)
	d.signIn("access/login", setup)
}

func TestIOSLoginPairing(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	reviewer := d.browser("local")
	d.request("POST", "pairings/start", nil, obj{"purpose": "LOGIN", "name": "Unknown client"}, 400)
	start := d.request("POST", "pairings/start", nil, obj{"purpose": "LOGIN", "name": "JAgent iOS"}, 200)
	info := d.request("POST", "pairings/info", reviewer, obj{"code": start["code"]}, 200)
	if info["purpose"] != "LOGIN" || info["device"].(obj)["name"] != "JAgent iOS" {
		t.Fatal(info)
	}
	d.request("POST", "pairings/approve", reviewer, obj{"id": info["id"], "code": start["code"], "purpose": "LOGIN", "userId": "local"}, 200)
	poll := d.request("POST", "pairings/poll", nil, obj{"claim": start["claim"]}, 200)
	if poll["approved"] != true || poll["userId"] != "local" || poll["purpose"] != "LOGIN" {
		t.Fatal(poll)
	}
	session := d.signIn("pairings/finish", obj{"claim": start["claim"], "purpose": "LOGIN", "userId": poll["userId"]})
	status := d.request("GET", "access/status", session, nil, 200)
	if status["authenticated"] != true || status["originDeviceId"] != nil {
		t.Fatal(status)
	}
}

func TestNamedAccountPasswordLifecycle(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	d.s.SetAdminToken("operator")
	admin := map[string]string{"Authorization": "Admin operator"}
	user := d.request("POST", "admin/users", admin, obj{"username": "Alice"}, 200)
	id := user["userId"].(string)
	d.request("POST", "admin/users", admin, obj{"username": "alice"}, 409)
	d.request("POST", "admin/users", admin, obj{"username": "local"}, 400)
	first := d.signIn("pairings/finish", d.loginClaim(admin, "alice", id))
	d.request("POST", "access/setup", first, obj{"password": "too short"}, 400)
	login := obj{"username": "ALICE", "password": "first long passphrase"}
	d.request("POST", "access/setup", first, login, 200)
	d.request("POST", "access/login", nil, obj{"username": "alice", "password": "wrong"}, 401)
	second := d.signIn("access/login", login)
	paired := d.signIn("pairings/finish", d.loginClaim(second, "", id))
	change := obj{"currentPassword": "wrong", "password": "second long passphrase"}
	d.request("POST", "access/password", second, change, 401)
	change["currentPassword"] = login["password"]
	d.request("POST", "access/password", second, change, 200)
	d.request("POST", "access/login", nil, login, 401)
	login["password"] = change["password"]
	d.signIn("access/login", login)
	d.request("GET", "access/sessions", paired, nil, 401)
	d.request("GET", "access/sessions", second, nil, 200)
	pending := d.loginClaim(admin, id, id)
	d.request("POST", "admin/users/alice/reset-password", admin, obj{}, 200)
	d.request("POST", "pairings/finish", nil, pending, 410)
	d.request("POST", "access/login", nil, login, 401)
	d.request("GET", "access/sessions", second, nil, 401)
	d.request("POST", "admin/users/alice/revoke", admin, obj{}, 200)
	d.request("POST", "pairings/info", admin, obj{"user": "alice"}, 401)
	d.request("POST", "admin/users/alice/enable", admin, obj{}, 200)
	reset := d.signIn("pairings/finish", d.loginClaim(admin, "alice", id))
	d.request("POST", "access/setup", reset, login, 200)
}

func TestPasswordClientIP(t *testing.T) {
	t.Setenv("JAGENT_TRUSTED_PROXY_IP", "192.0.2.1")
	g := &newAuthFixture(t).s.passwords
	r := httptest.NewRequest("POST", "/access/login", nil)
	r.Header.Set("X-Real-IP", "2001:db8::1")
	r.RemoteAddr = "192.0.2.2:1234"
	if got := g.clientIP(r); got != "192.0.2.2" {
		t.Fatal("accepted untrusted client header", got)
	}
	r.RemoteAddr = "192.0.2.1:1234"
	if got := g.clientIP(r); got != "2001:db8::1" {
		t.Fatal("lost client IP", got)
	}
	r.Header.Add("X-Real-IP", "192.0.2.3")
	if got := g.clientIP(r); got != "192.0.2.1" {
		t.Fatal("accepted ambiguous header", got)
	}
}

func TestPasswordLimits(t *testing.T) {
	s := newAuthFixture(t).s
	const addr = "127.0.0.1"
	for range 10 {
		if s.acquirePassword(t.Context(), addr, "alice") != nil {
			t.Fatal("early rate limit")
		}
		s.passwords.release()
	}
	other := &Server{db: s.db}
	if other.acquirePassword(t.Context(), addr, "alice") == nil || other.acquirePassword(t.Context(), addr, "bob") != nil {
		t.Fatal("expected a limit per username")
	}
}

func TestSelfRegistration(t *testing.T) {
	t.Setenv("JAGENT_REGISTRATION_ENABLED", "")
	d := deviceTest{newAuthFixture(t), t}
	if d.request("GET", "access/status", nil, nil, 200)["registrationEnabled"] != true {
		t.Fatal("missing registration option")
	}
	const path = "access/register"
	const password = "first long passphrase"
	for _, name := range []string{"LOCAL", "user_other", "x"} {
		d.request("POST", path, nil, obj{"username": name, "password": password}, 400)
	}
	d.request("POST", path, nil, obj{"username": "alice", "password": "short"}, 400)
	account := obj{"username": "Alice", "password": password}
	d.request("POST", path, map[string]string{"Origin": "https://other.example"}, account, 403)
	d.request("POST", path, d.browser("local"), account, 409)
	first := d.signIn(path, account)
	user := d.request("GET", "access/status", first, nil, 200)["user"].(map[string]any)
	id := user["userId"].(string)
	if !strings.HasPrefix(id, "user_") || user["username"] != "alice" || user["hasPassword"] != true || user["canSetup"] == true {
		t.Fatal(user)
	}
	d.request("GET", "admin/users", first, nil, 401)
	d.request("POST", "access/setup", first, account, 403)
	account["username"] = "alice"
	d.request("POST", path, nil, account, 409)
	second := d.signIn("access/login", account)
	if d.request("GET", "access/status", second, nil, 200)["user"].(map[string]any)["userId"] != id {
		t.Fatal("login changed user")
	}
	cfg := obj{"url": "https://example.org", "headers": obj{"Authorization": "Bearer ${HOST_TOKEN}"}}
	d.request("POST", "mcp/test", first, obj{"name": "test", "config": cfg}, 400)
	content := jsonString(obj{"mcpServers": obj{"test": cfg}})
	if _, err := parseMCP(id, content); err == nil {
		t.Fatal("new account could use host credentials")
	}
	if _, err := parseMCP("local", content); err != nil {
		t.Fatal(err)
	}
}

func TestRegistrationDisabled(t *testing.T) {
	t.Setenv("JAGENT_REGISTRATION_ENABLED", "false")
	d := deviceTest{newAuthFixture(t), t}
	if d.request("GET", "access/status", nil, nil, 200)["registrationEnabled"] != false {
		t.Fatal("registration advertised when disabled")
	}
	d.request("POST", "access/register", nil, obj{"username": "alice", "password": "first long passphrase"}, 403)
}

func TestPhoneQRLogin(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	web := d.browser("local")
	account := obj{"userId": "local"}
	d.request("POST", "pairings/phone", nil, account, 401)
	d.request("POST", "pairings/phone", map[string]string{"Authorization": "Bearer " + d.token}, account, 401)
	d.request("POST", "pairings/phone", web, account, 400)
	web["X-Forwarded-Proto"] = "https"
	d.request("POST", "pairings/phone", web, obj{"userId": "other"}, 401)
	start := func() obj {
		at := now()
		r := d.request("POST", "pairings/phone", web, account, 200)
		if len(r) != 2 || !strings.HasPrefix(r["claim"].(string), "jdp_") || int64(r["expiresAt"].(float64)) < at+60000 || int64(r["expiresAt"].(float64)) > now()+60000 {
			t.Fatal("expected a private claim with a one-minute lifetime")
		}
		return obj{"claim": r["claim"]}
	}

	first, qr := start(), start()
	d.request("POST", "pairings/poll", nil, first, 410)
	d.request("POST", "pairings/phone/cancel", web, first, 200)
	d.request("POST", "pairings/phone/cancel", d.browser("local"), qr, 200)
	status := d.request("POST", "pairings/poll", nil, qr, 200)
	if status["purpose"] != "LOGIN" || status["approved"] != true || status["userId"] != "local" {
		t.Fatal(status)
	}
	d.request("POST", "pairings/finish", nil, obj{"purpose": "AGENT_TOKEN", "claim": qr["claim"], "userId": "local"}, 410)
	d.request("POST", "pairings/finish", nil, obj{"purpose": "LOGIN", "claim": qr["claim"], "userId": "other"}, 410)
	finish := obj{"purpose": "LOGIN", "claim": qr["claim"], "userId": "local"}
	phone := d.signIn("pairings/finish", finish)
	d.request("POST", "pairings/finish", nil, finish, 410)
	if status := d.request("GET", "access/status", phone, nil, 200); status["originDeviceId"] != nil || status["user"].(obj)["userId"] != "local" || status["user"].(obj)["canSetup"] == true {
		t.Fatal(status)
	}
	qr = start()
	d.request("POST", "pairings/phone/cancel", web, qr, 200)
	d.request("POST", "pairings/poll", nil, qr, 410)
	qr = start()
	if _, err := d.db.Exec("UPDATE harness_pairings SET expires_at=0"); err != nil {
		t.Fatal(err)
	}
	d.request("POST", "pairings/poll", nil, qr, 410)
	qr = start()
	if _, err := d.db.Exec("DELETE FROM harness_access WHERE secret_hash IN (SELECT session_hash FROM harness_pairings)"); err != nil {
		t.Fatal(err)
	}
	d.request("POST", "pairings/poll", nil, qr, 410)
	d.request("POST", "pairings/finish", nil, obj{"purpose": "LOGIN", "claim": qr["claim"], "userId": "local"}, 410)
	d.request("GET", "access/sessions", phone, nil, 200)
}
