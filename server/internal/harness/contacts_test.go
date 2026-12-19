package harness

import (
	"strings"
	"testing"
)

func TestJAgentContactsRequireMutualConsent(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	ctx := t.Context()
	if _, err := d.db.Exec("INSERT INTO harness_users(id,name,active,created_at) VALUES('alice','Alice',true,0),('other','Other',true,0)"); err != nil {
		t.Fatal(err)
	}
	local, alice := d.browser("local"), d.browser("alice")
	for _, owner := range []string{"local", "alice", "other"} {
		if err := d.s.ensurePrimaryAgent(ctx, owner); err != nil {
			t.Fatal(err)
		}
	}
	execute := func(owner, agent, op string, args obj, wantError bool) any {
		t.Helper()
		out, err := d.s.manage(ctx, owner, job{Agent: agent}, obj{"action": "execute", "operation": "contacts." + op, "arguments": args})
		if (err != nil) != wantError {
			t.Fatalf("%s %s, expected error=%v, got %v", owner, op, wantError, err)
		}
		return out
	}
	d.request("PUT", "contacts/local", local, obj{"label": "Me"}, 400)
	d.request("PUT", "contacts/alice", map[string]string{"Authorization": "Bearer " + d.token}, obj{"label": "Alice"}, 401)
	d.request("PUT", "contacts/alice", local, obj{"label": "Private label"}, 200)
	send := obj{"userId": "alice", "text": "Share the meeting time"}
	execute("local", primaryAgentID, "send", send, true)
	if items := execute("local", primaryAgentID, "list", obj{}, false).([]obj); len(items) != 0 {
		t.Fatalf("pending contact in agent list: %v", items)
	}
	d.request("PUT", "contacts/local", alice, obj{"label": "Team"}, 200)
	if items := execute("alice", primaryAgentID, "list", obj{}, false).([]obj); len(items) != 1 || items[0]["label"] != "Team" {
		t.Fatalf("contact labels must stay private: %v", items)
	}
	execute("local", "worker", "send", send, true)
	execute("local", primaryAgentID, "send", obj{"userId": "alice", "text": strings.Repeat("x", 2001)}, true)
	execute("local", primaryAgentID, "send", send, false)
	execute("alice", primaryAgentID, "send", obj{"userId": "local", "text": "Tomorrow at noon"}, false)
	read := func(owner, peer string, n int) {
		t.Helper()
		items := execute(owner, primaryAgentID, "read", obj{"userId": peer}, false).([]obj)
		if len(items) != n {
			t.Fatalf("%s/%s messages: %v", owner, peer, items)
		}
	}
	read("local", "alice", 2)
	read("alice", "local", 2)
	read("other", "local", 0)
	if code, data := d.call(t, "GET", "contacts/alice/messages", local, ""); code != 200 || !strings.Contains(string(data), "Tomorrow at noon") {
		t.Fatalf("missing reply: %d %s", code, data)
	}
	var count int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM harness_inbox").Scan(&count); err != nil || count != 0 {
		t.Fatalf("contact message queued work: %d, %v", count, err)
	}
	d.request("DELETE", "contacts/local", alice, nil, 200)
	read("local", "alice", 0)
	execute("local", primaryAgentID, "send", send, true)
}
