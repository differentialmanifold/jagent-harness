package harness

import (
	"errors"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
)

func TestAgentSettings(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	if _, err := d.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('alice','Alice',true,'alice',0)"); err != nil {
		t.Fatal(err)
	}
	alice, local := d.browser("alice"), d.browser("local")
	const path = "personal/agent-settings"
	d.request("GET", path, map[string]string{"Authorization": "Bearer " + d.token}, nil, 401)
	d.request("POST", path, alice, obj{"agent": "proactive", "enabled": true}, 400)
	for _, agent := range []string{"review", "dream", "recovery"} {
		if d.request("GET", path, alice, nil, 200)[agent] != true {
			t.Fatal(agent)
		}
		if d.request("POST", path, alice, obj{"agent": agent, "enabled": false}, 200)[agent] != false {
			t.Fatal(agent)
		}
		if d.request("GET", path, local, nil, 200)[agent] != true {
			t.Fatal("changed another account", agent)
		}
	}
	var chat string
	if err := d.db.QueryRow("SELECT id FROM harness_conversations WHERE owner='alice' LIMIT 1").Scan(&chat); err != nil {
		t.Fatal(err)
	}
	d.request("POST", "personal/agents/agent_primary/reviews", alice, obj{"sessionId": chat}, 400)
	j := job{Request: submission{Session: chat, Run: "too-large"}}
	if err := d.s.beginRepair(t.Context(), "alice", j, "turn", model.ErrContextLimit); !errors.Is(err, model.ErrContextLimit) {
		t.Fatal(err)
	}
	var paused bool
	if err := d.db.QueryRow("SELECT NOT enabled FROM harness_schedules WHERE owner='alice' AND id='dream'").Scan(&paused); err != nil || !paused {
		t.Fatal(paused, err)
	}
	for _, agent := range []string{"review", "dream", "recovery"} {
		if d.request("POST", path, alice, obj{"agent": agent, "enabled": true}, 200)[agent] != true {
			t.Fatal(agent)
		}
	}
}
