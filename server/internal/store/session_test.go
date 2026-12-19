package store

import (
	"path/filepath"
	"testing"
)

func TestUpgradeDecisionIndexToSessions(t *testing.T) {
	ctx := t.Context()
	path := "sqlite:" + filepath.Join(t.TempDir(), "sessions.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DROP INDEX harness_session_decision;
		CREATE UNIQUE INDEX harness_agent_decision ON harness_inbox(owner,agent) WHERE status='RUNNING';
		INSERT INTO harness_inbox VALUES ('owner','one','agent','first','USER','{}','RUNNING','','',1,'a','')`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const insert = "INSERT INTO harness_inbox VALUES ('owner',$1,'agent',$2,'USER','{}','RUNNING','','',2,$1,'')"
	if _, err = db.Exec(insert, "two", "second"); err != nil {
		t.Fatalf("a different conversation should run after upgrade: %v", err)
	}
	for _, state := range []string{"RUNNING", "WAITING_REPAIR"} {
		if _, err = db.Exec("UPDATE harness_inbox SET status=$1 WHERE id='one'", state); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(insert, "three", "first"); err == nil {
			t.Fatalf("another decision ran in the same %s conversation", state)
		}
	}
}
