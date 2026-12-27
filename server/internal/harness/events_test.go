package harness

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestChatStreamStartsLiveAndOnlySendsTextAndLifecycle(t *testing.T) {
	f := newAuthFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ss, err := f.s.newProjectSession(ctx, "local", "", sessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	emit := func(run string, kinds ...string) {
		t.Helper()
		j := job{Request: submission{Session: ss.ID, Run: run}}
		for _, kind := range kinds {
			payload := obj{"delta": "你好", "message": "private", "images": []string{"large"}}
			if err := f.s.event(ctx, "local", j, "turn", kind, payload); err != nil {
				t.Fatal(err)
			}
		}
	}
	open := func(query string) *bufio.Scanner {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "GET", f.server.URL+"/api/v1/sessions/"+ss.ID+"/events?"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+f.token)
		res, err := f.server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return bufio.NewScanner(res.Body)
	}
	read := func(stream *bufio.Scanner, name string) string {
		t.Helper()
		if !stream.Scan() || stream.Text() != "event: "+name || !stream.Scan() {
			t.Fatalf("expected event %q, got %q (%v)", name, stream.Text(), stream.Err())
		}
		data, ok := strings.CutPrefix(stream.Text(), "data: ")
		if !ok || !stream.Scan() || stream.Text() != "" {
			t.Fatalf("invalid event %q (%v)", name, stream.Err())
		}
		return data
	}
	emit("old", "message_update", "agent_end")
	stream := open("view=chat&recent=true")
	if marker := read(stream, "snapshot"); marker != "{}" {
		t.Fatal(marker)
	}
	emit("new", "agent_start", "message_start", "message_reasoning_update", "message_update", "model_retry",
		"tool_execution_start", "tool_execution_end", "message_end", "agent_end", "agent_error", "agent_stopped")
	for _, kind := range []string{"agent_start", "message_start", "message_update", "model_retry", "message_end", "agent_end", "agent_error", "agent_stopped"} {
		want := obj{"runId": "new", "type": kind}
		if kind == "message_update" {
			want["payload"] = obj{"delta": "你好"}
		}
		if got := read(stream, "event"); got != jsonString(want) {
			t.Fatalf("want %s, got %s", jsonString(want), got)
		}
	}
	ordinary := read(open("recent=true"), "snapshot")
	if !strings.Contains(ordinary, "private") || !strings.Contains(ordinary, "message_reasoning_update") {
		t.Fatal(ordinary)
	}
}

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
