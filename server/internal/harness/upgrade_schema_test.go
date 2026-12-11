package harness

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// A database created by an earlier release is kept across an upgrade.
// testdata/legacy_schema_v3.0.0.sql is the schema that release applied:
// harness_changes had no resource or sequence columns, so the knowledge audit
// write and the change history of this release fail on it unless store.Open
// upgrades the table.
func TestUpgradeMigratesLegacyChangesTable(t *testing.T) {
	ctx := t.Context()
	legacy, err := os.ReadFile("testdata/legacy_schema_v3.0.0.sql")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "jagent-go.db")
	old, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	profile := jsonString(agentProfile{ID: mainbot, Name: "mainbot", Disabled: []string{}, Revision: 1, Enabled: true})
	if _, err = old.Exec(string(legacy)); err != nil {
		t.Fatalf("legacy schema: %v", err)
	}
	if _, err = old.Exec(`INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','Local',true,$1,0)`, store.Hash("test-user-token")); err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec(`INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES('local',$1,1,$2,true)`, mainbot, profile); err != nil {
		t.Fatal(err)
	}
	// Audit rows written by the earlier release must survive the upgrade.
	for _, id := range []string{"c1", "c2"} {
		if _, err = old.Exec(`INSERT INTO harness_changes(owner,id,agent,revision,body) VALUES('local',$1,$2,1,'{}')`, id, mainbot); err != nil {
			t.Fatal(err)
		}
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(ctx, "sqlite:"+file)
	if err != nil {
		t.Fatalf("startup on the upgraded database: %v", err)
	}
	defer db.Close()
	var added int
	if err = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('harness_changes') WHERE name IN ('resource','sequence')`).Scan(&added); err != nil {
		t.Fatal(err)
	}
	if added != 2 {
		t.Fatalf("upgraded harness_changes gained %d of the resource/sequence columns (want 2)", added)
	}
	var rows, sequences int
	if err = db.QueryRow(`SELECT COUNT(*),COUNT(DISTINCT sequence) FROM harness_changes WHERE owner='local'`).Scan(&rows, &sequences); err != nil {
		t.Fatal(err)
	}
	if rows != 2 || sequences != 2 {
		t.Fatalf("upgraded harness_changes kept %d legacy rows (want 2) with %d distinct sequences (want 2)", rows, sequences)
	}
	if _, err = db.Exec(`INSERT INTO harness_changes(owner,id,agent,revision,body,resource,sequence) VALUES('local','dup',$1,1,'{}','',1)`, mainbot); err == nil {
		t.Error("upgraded harness_changes does not enforce UNIQUE(owner,resource,sequence)")
	}

	serverCtx, stopServer := context.WithCancel(ctx)
	s, err := New(serverCtx, db, model.Client{}, Source{})
	if err != nil {
		stopServer()
		t.Fatalf("startup on the upgraded database: %v", err)
	}
	defer func() { stopServer(); s.Wait() }()

	// The first knowledge write: mainbot saves a private Skill.
	if _, err = s.editKnowledge(ctx, "local", mainbot, "", "skills.save", "USER", obj{
		"revision": 1, "reason": "Upgrade regression", "path": "skills/notes/SKILL.md", "content": "Notes",
	}); err != nil {
		t.Fatalf("knowledge write on the upgraded database: %v", err)
	}
	var skills int
	if err = db.QueryRow(`SELECT COUNT(*) FROM harness_knowledge WHERE owner='local' AND path='skills/notes/SKILL.md'`).Scan(&skills); err != nil {
		t.Fatal(err)
	}
	history, err := s.changes(ctx, "local", mainbot, 0)
	if err != nil {
		t.Fatalf("change history on the upgraded database: %v", err)
	}
	// Two legacy audit rows plus the audit of the write above.
	if n := len(history.([]obj)); skills != 1 || n != 3 {
		t.Fatalf("after the knowledge write: %d skill rows (want 1), %d change entries (want 3)", skills, n)
	}
}
