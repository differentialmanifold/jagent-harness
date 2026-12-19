package harness

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type deviceTest struct {
	*authFixture
	t *testing.T
}

func (d deviceTest) request(method, path string, headers map[string]string, body any, want int) obj {
	d.t.Helper()
	status, raw := d.call(d.t, method, path, headers, jsonString(body))
	if status != want {
		d.t.Fatalf("%s %s: got %d, want %d: %s", method, path, status, want, raw)
	}
	var result obj
	if len(raw) > 0 && raw[0] == '{' {
		if err := json.Unmarshal(raw, &result); err != nil {
			d.t.Fatal(err)
		}
	}
	return result
}

func (d deviceTest) browser(id string) map[string]string {
	d.t.Helper()
	secret := store.Secret("cookie_")
	if _, err := d.db.Exec("INSERT INTO harness_access(secret_hash,user_id,expires_at) VALUES($1,$2,$3)", store.Hash(secret), id, now()+300000); err != nil {
		d.t.Fatal(err)
	}
	return map[string]string{"Cookie": "jagent_session=" + secret}
}

func testDescriptor(id string) obj {
	return obj{"deviceId": id, "runnerType": "desktop", "name": "Desk", "platform": "linux", "tools": []obj{{"name": "read", "parameters": obj{"type": "object"}}}}
}

func TestDeviceEnrollmentAndScope(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	if _, err := d.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('alice','Alice',true,'hash',0)"); err != nil {
		t.Fatal(err)
	}
	alice, local := d.browser("alice"), d.browser("local")
	// No online device is required to sign in, chat or approve the first one.
	d.request("GET", "personal/agents/agent_primary/conversations", alice, nil, 200)
	d.request("GET", "devices", alice, nil, 200)
	preview := obj{"purpose": "DEVICE", "name": "Desk", "platform": "linux", "runnerType": "desktop", "tools": []string{"read"}}
	start := d.request("POST", "pairings/start", nil, preview, 200)
	review := obj{"code": start["code"]}
	poll := obj{"claim": start["claim"]}
	d.request("POST", "pairings/info", nil, review, 401)
	info := d.request("POST", "pairings/info", alice, review, 200)
	if info["claim"] != nil || info["device"].(map[string]any)["name"] != "Desk" {
		t.Fatal(info)
	}
	review["id"] = info["id"]
	review["purpose"], review["userId"] = "DEVICE", "alice"
	if d.request("POST", "pairings/poll", nil, poll, 200)["approved"] != false {
		t.Fatal("premature approval")
	}
	d.request("POST", "pairings/approve", alice, review, 200)
	d.request("POST", "pairings/approve", local, review, 401)
	if got := d.request("POST", "pairings/poll", nil, poll, 200); got["userId"] != "alice" {
		t.Fatal(got)
	}
	secret := strings.Repeat("a", 64)
	proof := map[string]string{"X-Device-Secret": secret}
	r := testDescriptor("one")
	finish := obj{"purpose": "DEVICE", "device": r, "userId": "local", "claim": start["claim"]}
	d.request("POST", "pairings/finish", proof, finish, 410)
	finish["userId"] = "alice"
	r["name"] = "Different"
	d.request("POST", "pairings/finish", proof, finish, 410)
	r["name"] = "Desk"
	d.request("POST", "pairings/finish", proof, finish, 200)
	d.request("POST", "pairings/finish", proof, finish, 410)
	d.request("POST", "pairings/poll", nil, poll, 410)
	d.request("GET", "devices/one", local, nil, 404)
	if v := d.request("GET", "devices/one", alice, nil, 200); v["deviceId"] != "one" || v["runnerType"] != "desktop" || v["online"] != false {
		t.Fatal(v)
	}
	auth := map[string]string{"Authorization": "Device " + secret}
	d.request("POST", "device/register", auth, r, 200)
	d.request("GET", "source/manifest", auth, nil, 200)
	d.request("POST", "device/register", auth, testDescriptor("two"), 403)
	d.request("POST", "device/register", map[string]string{"Authorization": "Bearer " + d.token}, r, 401)
	for _, path := range []string{"models", "sessions", "access/identity", "devices", "personal/agents"} {
		d.request("GET", path, auth, nil, 401)
	}
	d.request("POST", "pairings/info", auth, nil, 401)
	d.request("POST", "devices/enroll", auth, r, 401)
	for _, id := range []string{"one", "two"} {
		j := job{Device: id, Request: submission{Run: id, Session: id}}
		if _, err := d.db.Exec(`INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at)
            VALUES('alice',$1,$1,$1,'INTERRUPTED',false,$2,'','[]',0)`, id, jsonString(j)); err != nil {
			t.Fatal(err)
		}
	}
	d.request("GET", "device/runs/one", auth, nil, 200)
	d.request("GET", "device/runs/two", auth, nil, 404)
	d.request("GET", "sessions/two/state", auth, nil, 404)
	d.request("DELETE", "devices/one", local, nil, 404)
	d.request("DELETE", "devices/one", alice, nil, 200)
	d.request("POST", "device/register", auth, r, 401)
	d.request("GET", "devices", alice, nil, 200)
	if got := d.request("GET", "devices/one", alice, nil, 200); got["revoked"] != true || got["online"] != false {
		t.Fatal(got)
	}
}

func TestSessionEnrollmentAndRevocation(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	cookie := d.browser("local")
	secret := strings.Repeat("s", 64)
	cookie["X-Device-Secret"] = secret
	r := testDescriptor("desk")
	d.request("POST", "devices/enroll", cookie, obj{"deviceId": "desk"}, 400)
	d.request("POST", "devices/enroll", cookie, r, 200)
	if got := d.request("GET", "access/status", cookie, nil, 200); got["originDeviceId"] != "desk" {
		t.Fatal(got)
	}
	other := d.browser("local")
	if got := d.request("GET", "access/status", other, nil, 200); got["originDeviceId"] != nil {
		t.Fatal(got)
	}
	d.request("DELETE", "devices/desk", other, nil, 200)
	if got := d.request("GET", "access/status", cookie, nil, 200); got["originDeviceId"] != nil || got["authenticated"] != true {
		t.Fatal(got)
	}
	d.request("POST", "devices/enroll", cookie, r, 403)
	cookie["X-Previous-Secret"] = secret
	cookie["X-Device-Secret"] = strings.Repeat("x", 64)
	d.request("POST", "devices/enroll", cookie, r, 200)
	d.request("POST", "device/register", map[string]string{"Authorization": "Device " + secret}, r, 401)
	d.request("POST", "device/register", map[string]string{"Authorization": "Device " + cookie["X-Device-Secret"]}, r, 200)
}

func TestDevicePairExpiryAndRejection(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	preview := obj{"purpose": "DEVICE", "name": "Desk", "platform": "linux", "runnerType": "desktop", "tools": []string{"read"}}
	for _, mode := range []string{"expire", "reject", "logout"} {
		cookie := d.browser("local")
		start := d.request("POST", "pairings/start", nil, preview, 200)
		review := obj{"code": start["code"]}
		review["id"] = d.request("POST", "pairings/info", cookie, review, 200)["id"]
		review["purpose"], review["userId"] = "DEVICE", "local"
		switch mode {
		case "expire":
			if _, err := d.db.Exec("UPDATE harness_pairings SET expires_at=0"); err != nil {
				t.Fatal(err)
			}
			d.request("POST", "pairings/approve", cookie, review, 410)
		case "reject":
			d.request("POST", "pairings/reject", cookie, review, 200)
		case "logout":
			d.request("POST", "pairings/approve", cookie, review, 200)
			if _, err := d.db.Exec("DELETE FROM harness_access"); err != nil {
				t.Fatal(err)
			}
		}
		d.request("POST", "pairings/poll", nil, obj{"claim": start["claim"]}, 410)
		d.request("POST", "pairings/finish", map[string]string{"X-Device-Secret": strings.Repeat("s", 64)}, obj{"purpose": "DEVICE", "userId": "local", "claim": start["claim"], "device": testDescriptor("desk")}, 410)
	}
}

func TestDeviceTargetAndProjectBinding(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	ctx := t.Context()
	cookie := d.browser("local")
	for _, id := range []string{"first", "second"} {
		cookie["X-Device-Secret"] = strings.Repeat(id, 16)
		d.request("POST", "devices/enroll", cookie, testDescriptor(id), 200)
		d.request("POST", "device/register", map[string]string{"Authorization": "Device " + cookie["X-Device-Secret"]}, testDescriptor(id), 200)
	}
	d.request("GET", "personal/agents", cookie, nil, 200)
	p, err := getProfile(ctx, d.db, "local", primaryAgentID)
	if err != nil || p.Device != "first" {
		t.Fatal(p, err)
	}
	j := job{Agent: primaryAgentID, OriginDevice: "second"}
	discovery, err := d.s.agentAction(ctx, "local", j, obj{"action": "discover"})
	if err != nil || discovery.(obj)["currentDeviceId"] != "first" || len(discovery.(obj)["devices"].([]deviceSummary)) != 2 {
		t.Fatal(discovery, err)
	}
	open := obj{"action": "open", "deviceId": "second"}
	result, err := d.s.projectAction(ctx, "local", j, p, open)
	if err != nil {
		t.Fatal(err)
	}
	v := result.(session)
	if v.Device != "second" {
		t.Fatal(v)
	}
	open["projectId"] = v.Project
	open["deviceId"] = "first"
	if _, err := d.s.projectAction(ctx, "local", j, p, open); err == nil {
		t.Fatal("changed device for an existing project")
	}
	open["deviceId"] = "second"
	if _, err := d.s.projectAction(ctx, "local", j, agentProfile{ID: "worker", Device: "first"}, open); err == nil {
		t.Fatal("worker used unassigned device")
	}
	if _, err := d.s.projectAction(ctx, "different", j, p, obj{"action": "open", "deviceId": "second"}); err == nil {
		t.Fatal("used another account's device")
	}

	d.request("POST", "chat", cookie, obj{"sessionId": v.ID, "originDeviceId": "spoofed", "messages": []obj{{"role": "user", "content": "hello"}}}, 400)
	for _, phase := range []string{"CLAIMED", "QUEUED"} {
		work, err := d.s.enqueueRun(ctx, "local", submission{Session: v.ID, Run: phase, OriginDevice: "first", Messages: []input{{Role: "user", Content: "hello"}}}, "", nil)
		if err != nil || work.OriginDevice != "first" || work.Device != "second" {
			t.Fatal(work, err)
		}
		if phase == "CLAIMED" {
			if _, err = d.db.Exec("UPDATE harness_runs SET phase='CLAIMED' WHERE id='CLAIMED'"); err != nil {
				t.Fatal(err)
			}
		}
		d.request("DELETE", "devices/second", cookie, nil, 200)
		stopped, err := getJob(ctx, d.db, "local", phase)
		if err != nil || !stopped.Cancelled || stopped.Status != "CANCELLED" {
			t.Fatal(stopped, err)
		}
		if phase == "CLAIMED" {
			cookie["X-Previous-Secret"] = cookie["X-Device-Secret"]
			cookie["X-Device-Secret"] = strings.Repeat("b", 64)
			d.request("POST", "devices/enroll", cookie, testDescriptor("second"), 200)
			d.request("POST", "device/register", map[string]string{"Authorization": "Device " + cookie["X-Device-Secret"]}, testDescriptor("second"), 200)
		}
	}
}
