package harness

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestNotificationsCoalesceAndReleaseIdleKeys(t *testing.T) {
	s := &Server{}
	first, closeFirst := s.listen("chat")
	second, closeSecond := s.listen("chat")
	s.signal("chat")
	s.signal("chat")
	if len(first) != 1 || len(second) != 1 {
		t.Fatal("each subscriber needs one pending notification")
	}
	<-first
	<-second
	closeFirst()
	s.signal("chat")
	if len(first) != 0 || len(second) != 1 {
		t.Fatal("closing one subscriber affected another")
	}
	closeSecond()
	if len(s.waiting) != 0 {
		t.Fatal("idle subscription retained after last disconnect")
	}
}

func TestRunStreamReplaysOnlyThisRunBeforeResponse(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	ss, err := f.s.newProjectSession(ctx, "local", "", sessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	answer := response{Session: ss.ID, Run: "current", Status: "COMPLETED", Answer: "done", Tools: []call{}}
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		// Reading a receipt must not depend on decoding the original job.
		if _, err := tx.ExecContext(ctx, `INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at)
			VALUES('local','current',$1,'','COMPLETED',false,'',$2,'[]',0)`, ss.ID, jsonString(answer)); err != nil {
			return err
		}
		for _, run := range []string{"older", "current"} {
			for _, kind := range []string{"agent_start", "agent_end"} {
				if err := addEvent(ctx, tx, "local", ss.ID, run, "", kind, obj{}); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	status, data := f.bearer(t, "GET", "runs/current/events", "")
	blocks := strings.Split(strings.TrimSpace(string(data)), "\n\n")
	if status != 200 || len(blocks) != 3 || !strings.HasPrefix(blocks[0], "event: agent_start\n") || !strings.HasPrefix(blocks[1], "event: agent_end\n") || strings.Contains(string(data), "older") {
		t.Fatalf("unexpected stream %d: %s", status, data)
	}
	var got response
	raw, ok := strings.CutPrefix(blocks[2], "event: response\ndata: ")
	if !ok || json.Unmarshal([]byte(raw), &got) != nil || got.Run != answer.Run || got.Answer != answer.Answer {
		t.Fatal(blocks[2])
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if len(f.s.waiting[key("local", "session", ss.ID)]) != 0 {
		t.Fatal("completed run still subscribed")
	}
}
