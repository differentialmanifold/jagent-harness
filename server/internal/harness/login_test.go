package harness

import (
	"net/http"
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

func TestPasswordLimits(t *testing.T) {
	var g passwordGuard
	const addr = "127.0.0.1:3456"
	for range 10 {
		if !g.acquire(addr, "alice") {
			t.Fatal("early rate limit")
		}
		g.release()
	}
	if g.acquire(addr, "alice") || !g.acquire(addr, "bob") {
		t.Fatal("expected a limit per username")
	}
}
