package harness

import (
	"database/sql"
	"maps"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func TestTransferOrigin(t *testing.T) {
	for _, learning := range []string{"true", "false"} {
		t.Run("learning="+learning, func(t *testing.T) {
			t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", learning)
			ctx := t.Context()
			db, _ := replicaDB(t)
			err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
				const owner, chat = "local", "chat"
				check := func(run, source, parent, device string, allowed bool) {
					t.Helper()
					r := receipt{ID: run, Run: run, Session: chat, Agent: primaryAgentID, Source: source, Parent: parent, OriginDevice: device}
					if err := enqueue(ctx, tx, owner, r); err != nil {
						t.Fatal(err)
					}
					if _, err := tx.Exec("UPDATE harness_inbox SET status='RUNNING' WHERE id=$1", run); err != nil {
						t.Fatal(err)
					}
					j := job{Agent: primaryAgentID, Request: submission{Session: chat, Run: run}}
					origin, err := transferOrigin(ctx, tx, owner, j)
					if (err == nil) != allowed || allowed && origin.OriginDevice != "laptop" {
						t.Fatalf("%s: origin %v, error %v", run, origin, err)
					}
					if _, err := tx.Exec("UPDATE harness_inbox SET status='DONE' WHERE id=$1", run); err != nil {
						t.Fatal(err)
					}
					if _, err := transferOrigin(ctx, tx, owner, j); err == nil {
						t.Fatal("transfer after run finished")
					}
				}
				check("request", "USER", "", "laptop", true)
				if err := linkWork(ctx, tx, owner, chat, "request", "project"); err != nil {
					return err
				}
				check("callback", "PROJECT", "project", "", true)
				check("unlinked", "PROJECT", "unknown", "", false)
				check("peer", "AGENT_REPLY", "project", "", false)
				check("timer", "CHECK", "project", "", false)
				check("schedule", "SCHEDULED", "", "", false)
				check("scheduled-project", "PROJECT", "schedule", "", false)
				check("external", "FEISHU", "", "laptop", true)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestKnowledgeTransfer(t *testing.T) {
	ctx := t.Context()
	db, _ := replicaDB(t)
	s := &Server{db: db}
	for _, owner := range []string{"alice", "bob"} {
		if _, err := db.Exec("INSERT INTO harness_users(id,name,active,created_at) VALUES($1,$1,true,0)", owner); err != nil {
			t.Fatal(err)
		}
		if err := s.ensurePrimaryAgent(ctx, owner); err != nil {
			t.Fatal(err)
		}
	}
	profile := func(owner string) agentProfile {
		t.Helper()
		p, err := getProfile(ctx, db, owner, primaryAgentID)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	const script = "skills/check/scripts/check.py"
	const manifest = "skills/check/SKILL.md"
	const memory = "memory/工厂/bearings.md"
	source := map[string]string{
		script:        strings.Repeat("# test\n", 50000),
		manifest:      "# Check\nRun scripts/check.py",
		memory:        "Use a copper bearing.\n",
		"memory.json": `{"工厂/bearings.md":{"topic":"lesson","keywords":["机械","spindle"]}}`,
		"insights.md": "Check measurements twice.",
	}
	j := job{Agent: primaryAgentID, Request: submission{Session: "transfer"}}
	apply := func(owner string, files map[string]string, added, skipped int) {
		t.Helper()
		a, b, err := s.importKnowledge(ctx, owner, j, profile(owner), "all", files)
		if err != nil || a != added || b != skipped {
			t.Fatalf("added %d skipped %d: %v", a, b, err)
		}
	}
	apply("alice", source, 4, 0)
	export := func(owner, scope string) map[string]string {
		t.Helper()
		files, err := s.knowledgeFiles(ctx, owner, scope)
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	if files := export("alice", "skills"); len(files) != 2 || files[script] != source[script] {
		t.Fatal("expected only the custom Skill and script")
	}
	if files := export("alice", "memory"); len(files) != 3 || files[memory] != source[memory] {
		t.Fatal("expected only memory, metadata and insights")
	}
	bundle := export("alice", "all")
	if !maps.Equal(bundle, source) {
		t.Fatal("changed contents or included built-in files")
	}
	apply("bob", bundle, 4, 0)
	hits, err := wiki.Search(ctx, db, "bob", "spindle", 0, 5)
	if err != nil || len(hits) != 1 || hits[0].Topic != "lesson" || hits[0].Content != source[memory] {
		t.Fatal("missing indexed memory", hits, err)
	}
	// Collisions skip a whole Skill, including files that didn't previously exist.
	bundle[script] = "replacement"
	bundle["skills/check/new.py"] = "another version"
	bundle[memory] = "replacement"
	bundle["insights.md"] = "replacement"
	apply("bob", bundle, 0, 5)
	if !maps.Equal(export("bob", "all"), source) {
		t.Fatal("import overwrote existing knowledge")
	}
	var changes int
	if err := db.QueryRow("SELECT COUNT(*) FROM harness_changes WHERE owner='bob'").Scan(&changes); err != nil || changes != 3 {
		t.Fatal(changes, err)
	}
	before := profile("bob")
	for _, bad := range []map[string]string{
		{"memory/../unsafe.md": "unsafe"},
		{"skills/x/SKILL.md": "# X", "skills/x/../../unsafe": "unsafe"},
		{"skills/x/scripts/only.py": "missing manifest"},
		{"memory/ok.md": "test", "memory/z.md": strings.Repeat("x", 24001)},
		{"memory/ok.md": "test", "skills/jagent-help/SKILL.md": "# overwrite built-in"},
		{"memory/ok.md": "test", "memory.json": "{"},
	} {
		if _, _, err := s.importKnowledge(ctx, "bob", j, before, "all", bad); err == nil {
			t.Fatal("accepted invalid import")
		}
	}
	if profile("bob").Revision != before.Revision || !maps.Equal(export("bob", "all"), source) {
		t.Fatal("partial import committed")
	}
	if _, _, err := s.importKnowledge(ctx, "bob", j, before, "skills", source); err == nil {
		t.Fatal("accepted memory in a skills-only transfer")
	}
}

func TestKnowledgeTransferRequiresSelectedDevice(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	enroll := func(id, secret string) map[string]string {
		login := d.browser("local")
		login["X-Device-Secret"] = secret
		d.request("POST", "devices/enroll", login, testDescriptor(id), 200)
		return map[string]string{"Authorization": "Device " + secret}
	}
	selected := enroll("first", strings.Repeat("a", 64))
	other := enroll("second", strings.Repeat("b", 64))
	if _, err := d.db.Exec(`INSERT INTO harness_device_requests(owner,device_id,id,kind,payload,retry_at,expires,result)
 VALUES('local','first','transfer','knowledgeRequest','{}',0,$1,'')`, now()+60000); err != nil {
		t.Fatal(err)
	}
	reply := obj{"requestId": "transfer", "path": "/share", "files": map[string]string{"memory/test.md": "sample"}}
	const path = "device/requests/knowledge"
	d.request("POST", path, d.browser("local"), reply, 401)
	if d.request("POST", path, other, reply, 200)["accepted"] != false ||
		d.request("POST", "device/requests/result", selected, reply, 200)["accepted"] != false ||
		d.request("POST", path, selected, reply, 200)["accepted"] != true ||
		d.request("POST", path, selected, reply, 200)["accepted"] != false {
		t.Fatal("expected one response from the selected device on the knowledge route")
	}
}
