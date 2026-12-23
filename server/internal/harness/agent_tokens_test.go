package harness

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func (d deviceTest) pairAssistant(browser map[string]string, name string) obj {
	d.t.Helper()
	start := d.request("POST", "pairings/start", nil, obj{"purpose": "AGENT_TOKEN", "name": name}, 200)
	info := d.request("POST", "pairings/info", browser, obj{"code": start["code"]}, 200)
	owner := info["user"].(map[string]any)["userId"]
	d.request("POST", "pairings/approve", browser, obj{
		"code": start["code"], "id": info["id"], "purpose": info["purpose"], "userId": owner,
	}, 200)
	return d.request("POST", "pairings/finish", nil, obj{
		"claim": start["claim"], "purpose": info["purpose"], "userId": owner,
	}, 200)
}

func TestExternalAgentTokens(t *testing.T) {
	t.Setenv("JAGENT_REGISTRATION_ENABLED", "true")
	d := deviceTest{newAuthFixture(t), t}
	const path = "access/tokens"
	const chats = "personal/agents/agent_primary/conversations"
	const password = "first long passphrase"
	alice := d.signIn("access/register", obj{"username": "alice", "password": password})
	bob := d.signIn("access/register", obj{"username": "bob", "password": password})
	owner := d.request("GET", "access/status", alice, nil, 200)["user"].(map[string]any)["userId"]
	d.request("POST", path, alice, obj{"name": "test"}, 405)
	first := d.pairAssistant(alice, " Codex ")
	second := d.pairAssistant(alice, "Notebook")
	id, token := first["id"].(string), first["token"].(string)
	headers := map[string]string{"Authorization": "Bearer " + token}
	other := map[string]string{"Authorization": "Bearer " + second["token"].(string)}
	var hash string
	if err := d.db.QueryRow("SELECT secret_hash FROM harness_agent_tokens WHERE id=$1 AND user_id=$2", id, owner).Scan(&hash); err != nil || hash != store.Hash(token) {
		t.Fatalf("expected an owner-bound token digest: %v", err)
	}
	status, raw := d.call(t, "GET", path, alice, "")
	var list []agentToken
	if status != 200 || json.Unmarshal(raw, &list) != nil || len(list) != 2 || first["name"] != "Codex" || strings.Contains(string(raw), `"token":`) || strings.Contains(string(raw), hash) {
		t.Fatal("invalid token listing or exposed credentials")
	}
	if code, raw := d.call(t, "GET", path, bob, ""); code != 200 || strings.TrimSpace(string(raw)) != "[]" {
		t.Fatal("another user could list Alice's tokens")
	}
	d.request("DELETE", path+"/"+id, map[string]string{"Origin": "https://other.example", "Cookie": alice["Cookie"]}, nil, 403)
	d.request("DELETE", path+"/"+id, bob, nil, 200)
	if u := d.request("GET", "access/identity", headers, nil, 200); u["userId"] != owner {
		t.Fatal("token authenticated the wrong account")
	}
	for _, forbidden := range []string{"devices", "personal/agents/agent_other/conversations"} {
		d.request("GET", forbidden, headers, nil, 403)
	}
	d.request("POST", "models", headers, obj{}, 403)
	d.request("GET", path, headers, nil, 401)
	d.request("DELETE", path+"/"+id, headers, nil, 401)
	d.request("GET", "models", headers, nil, 200)
	d.request("GET", "personal/agents/agent_primary/cards", headers, nil, 200)
	d.request("GET", chats, headers, nil, 200)
	chat := d.request("POST", chats, headers, obj{"title": "Alice's chat"}, 200)
	thread := chats + "/" + chat["sessionId"].(string)
	d.request("GET", thread+"/history", bob, nil, 404)
	d.request("GET", thread+"/history", headers, nil, 200)
	d.request("POST", thread, headers, obj{"text": "Hello", "messageId": "msg_first"}, 200)
	d.request("GET", thread+"/status?messageId=msg_first", headers, nil, 200)
	d.request("POST", thread+"/delete", headers, nil, 403)
	d.request("DELETE", path+"/"+id, alice, nil, 200)
	d.request("GET", chats, headers, nil, 401)
	d.request("GET", chats, other, nil, 200)
	d.request("POST", "access/password", alice, obj{"currentPassword": password, "password": "another long passphrase"}, 200)
	d.request("GET", chats, other, nil, 401)
	d.request("GET", "access/identity", map[string]string{"Authorization": "Bearer " + d.token}, nil, 200)
}

func TestAgentTokenSurvivesSignOutButNotAccountRevocation(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	d.s.SetAdminToken("operator")
	admin := map[string]string{"Authorization": "Admin operator"}
	browser := d.browser("local")
	created := d.pairAssistant(browser, "Codex")
	auth := map[string]string{"Authorization": "Bearer " + created["token"].(string)}
	session := store.Hash(strings.TrimPrefix(browser["Cookie"], "jagent_session="))
	d.request("DELETE", "access/sessions/"+session, browser, nil, 200)
	d.request("GET", "access/identity", auth, nil, 200)
	d.request("POST", "admin/users/local/revoke", admin, obj{}, 200)
	d.request("GET", "access/identity", auth, nil, 401)
	d.request("POST", "admin/users/local/enable", admin, obj{}, 200)
	d.request("GET", "access/identity", auth, nil, 401)
}

func TestPairAgentToken(t *testing.T) {
	t.Setenv("JAGENT_REGISTRATION_ENABLED", "true")
	d := deviceTest{newAuthFixture(t), t}
	d.s.SetAdminToken("operator")
	admin := map[string]string{"Authorization": "Admin operator"}
	alice := d.signIn("access/register", obj{"username": "alice", "password": "first long passphrase"})
	owner := d.request("GET", "access/status", alice, nil, 200)["user"].(map[string]any)["userId"]
	other := d.browser("local")
	for _, name := range []string{" ", "a\nb", "a\u202eb", strings.Repeat("x", 81)} {
		d.request("POST", "pairings/start", nil, obj{"purpose": "AGENT_TOKEN", "name": name}, 400)
	}
	start := d.request("POST", "pairings/start", nil, obj{"purpose": "AGENT_TOKEN", "name": " Codex ", "userId": "local"}, 200)
	review := obj{"code": start["code"]}
	d.request("POST", "pairings/info", admin, review, 403)
	d.request("POST", "pairings/info", map[string]string{"Authorization": "Bearer " + d.token}, review, 401)
	info := d.request("POST", "pairings/info", alice, review, 200)
	if info["purpose"] != "AGENT_TOKEN" || info["device"].(map[string]any)["name"] != "Codex" || info["claim"] != nil {
		t.Fatal("wrong approval preview")
	}
	id := info["id"].(string)
	review["purpose"], review["id"], review["userId"] = "AGENT_TOKEN", id, owner
	finish := obj{"purpose": "AGENT_TOKEN", "claim": start["claim"], "userId": owner}
	if d.request("POST", "pairings/poll", nil, finish, 200)["approved"] != false {
		t.Fatal("unexpected approval")
	}
	d.request("POST", "pairings/finish", nil, finish, 410)
	d.request("POST", "pairings/approve", admin, review, 403)
	d.request("POST", "pairings/approve", other, review, 401)
	d.request("POST", "pairings/approve", alice, review, 200)
	checkList := func(pending bool) {
		t.Helper()
		status, raw := d.call(t, "GET", "access/tokens", alice, "")
		var list []agentToken
		if status != 200 || json.Unmarshal(raw, &list) != nil || len(list) != 1 || list[0].ID != id || list[0].Name != "Codex" || (list[0].PendingUntil > 0) != pending || list[0].Token != "" || strings.Contains(string(raw), start["claim"].(string)) {
			t.Fatal("expected only safe token metadata")
		}
	}
	checkList(true)
	d.request("DELETE", "access/tokens/"+id, other, nil, 200)
	if got := d.request("POST", "pairings/poll", nil, finish, 200); got["approved"] != true || got["userId"] != owner || got["token"] != nil {
		t.Fatal("wrong approval")
	}
	d.request("POST", "pairings/finish", nil, obj{"purpose": "LOGIN", "claim": start["claim"], "userId": owner}, 410)
	d.request("POST", "pairings/finish", nil, obj{"purpose": "AGENT_TOKEN", "claim": start["code"], "userId": owner}, 410)
	d.request("POST", "pairings/finish", nil, obj{"purpose": "AGENT_TOKEN", "claim": start["claim"], "userId": "local"}, 410)
	finish["name"] = "replacement"
	token := d.request("POST", "pairings/finish", nil, finish, 200)
	if token["id"] != id || token["name"] != "Codex" {
		t.Fatal("token does not match the reviewed assistant")
	}
	checkList(false)
	d.request("POST", "pairings/finish", nil, finish, 410)
	auth := map[string]string{"Authorization": "Bearer " + token["token"].(string)}
	if d.request("GET", "access/identity", auth, nil, 200)["userId"] != owner {
		t.Fatal("wrong account")
	}
	d.request("POST", "pairings/approve", auth, review, 401)
	d.request("DELETE", "access/tokens/"+id, alice, nil, 200)
	d.request("GET", "access/identity", auth, nil, 401)
}

func TestAgentPairingCancelled(t *testing.T) {
	for _, reason := range []string{"rejected", "revoked", "expired", "signed out"} {
		t.Run(reason, func(t *testing.T) {
			d := deviceTest{newAuthFixture(t), t}
			session := d.browser("local")
			start := d.request("POST", "pairings/start", nil, obj{"purpose": "AGENT_TOKEN", "name": "Codex"}, 200)
			review := obj{"code": start["code"], "purpose": "AGENT_TOKEN", "userId": "local"}
			review["id"] = d.request("POST", "pairings/info", session, review, 200)["id"]
			if reason == "rejected" {
				d.request("POST", "pairings/reject", session, review, 200)
			} else {
				d.request("POST", "pairings/approve", session, review, 200)
				switch reason {
				case "revoked":
					d.request("DELETE", "access/tokens/"+review["id"].(string), session, nil, 200)
				case "expired":
					if _, err := d.db.Exec("UPDATE harness_pairings SET expires_at=0"); err != nil {
						t.Fatal(err)
					}
				case "signed out":
					hash := store.Hash(strings.TrimPrefix(session["Cookie"], "jagent_session="))
					d.request("DELETE", "access/sessions/"+hash, session, nil, 200)
				}
			}
			finish := obj{"purpose": "AGENT_TOKEN", "claim": start["claim"], "userId": "local"}
			d.request("POST", "pairings/poll", nil, finish, 410)
			d.request("POST", "pairings/finish", nil, finish, 410)
			if code, raw := d.call(t, "GET", "access/tokens", d.browser("local"), ""); code != 200 || strings.TrimSpace(string(raw)) != "[]" {
				t.Fatal("cancelled request still listed")
			}
		})
	}
}
