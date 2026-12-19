package harness

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestReviewAfterFinalAnswerAcrossClarification(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "true")
	ctx := t.Context()
	var original atomic.Value
	var attempts atomic.Int32
	reviewStarted := make(chan struct{})
	releaseReview := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(releaseReview) })
	defer unblock()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Messages []model.Message
			Choice   string `json:"tool_choice"`
			Tools    []struct{ Function model.Tool }
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		if q.Choice != "required" {
			t.Error("Missing structured tool choice")
		}
		names := []string{}
		for _, t := range q.Tools {
			names = append(names, t.Function.Name)
		}
		tool := "reply_to_user"
		args := obj{"state": "open", "reply": "What format do you need?"}
		if slices.Contains(names, "submit_review") {
			if len(names) != 1 {
				t.Errorf("review tools %v", names)
			}
			tool = "submit_review"
			prompt := messageText(q.Messages[1])
			if strings.Contains(prompt, "unrelated marker") || !strings.Contains(prompt, "Original export question") || !strings.Contains(prompt, "What format") || !strings.Contains(prompt, "Always use CSV") || !strings.Contains(prompt, "Export is ready") {
				t.Error("wrong problem evidence")
			}
			if attempts.Add(1) == 1 {
				close(reviewStarted)
				select {
				case <-releaseReview:
				case <-r.Context().Done():
					return
				}
				args = obj{"action": "memory.add", "category": "preference", "content": "CSV exports", "evidenceRef": 999, "reason": "Explicit preference"}
			} else {
				var data struct {
					Evidence []struct {
						Ref     int `json:"evidenceRef"`
						Content string
					}
				}
				if err := json.Unmarshal([]byte(prompt), &data); err != nil {
					t.Error(err)
				}
				ref := 0
				for _, e := range data.Evidence {
					if e.Content == "Always use CSV" {
						ref = e.Ref
					}
				}
				args = obj{"action": "memory.add", "category": "preference", "content": "CSV exports", "evidenceRef": ref, "reason": "Explicit preference"}
			}
		} else if last := messageText(q.Messages[len(q.Messages)-1]); last == "Always use CSV" {
			args = obj{"state": "answered", "problemId": original.Load(), "reply": "Export is ready"}
		} else if last == "unrelated marker" || last == "Next question" {
			args["problemId"] = "new"
		}
		msg := model.Message{Role: "assistant", Calls: []model.Call{{ID: "call", Type: "function", Function: model.Function{Name: tool, Arguments: jsonString(args)}}}}
		_ = json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": msg}}})
	}))
	t.Cleanup(provider.Close)
	f := newAuthFixtureWithModel(t, model.Client{Config: model.Config{Model: "fixture", BaseURL: provider.URL, Window: 128000}, HTTP: provider.Client()})
	t.Cleanup(unblock)
	const base = "personal/agents/agent_primary/conversations"
	status, body := f.bearer(t, "GET", base, "")
	var chats []conversation
	if status != 200 || json.Unmarshal(body, &chats) != nil || len(chats) != 1 {
		t.Fatalf("initial chat %s", body)
	}
	chat := chats[0].ID
	send := func(id, text string) receipt {
		t.Helper()
		code, data := f.bearer(t, "POST", base+"/"+chat, jsonString(obj{"messageId": id, "text": text}))
		if code != 200 {
			t.Fatalf("send %d %s", code, data)
		}
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			r, err := getReceipt(ctx, f.db, "local", id)
			if err != nil {
				t.Fatal(err)
			}
			if r.Status == "DONE" {
				return r
			}
			if r.Status == "FAILED" {
				t.Fatal(r.Error)
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("response timed out")
		return receipt{}
	}
	first := send("first", "Original export question")
	original.Store(first.Run)
	send("side", "unrelated marker")
	if code, _ := f.bearer(t, "POST", "personal/agents/agent_primary/reviews", jsonString(obj{"sessionId": chat, "runId": first.Run})); code == 200 {
		t.Fatal("review before final answer")
	}
	if r := send("clarify", "Always use CSV"); r.Answer != "Export is ready" {
		t.Fatal(r)
	}
	select {
	case <-reviewStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("no background review")
	}
	// The reviewer is blocked on its model. The foreground session still runs.
	send("separate", "Next question")
	if code, out := f.bearer(t, "GET", base, ""); code != 200 || json.Unmarshal(out, &chats) != nil || len(chats) != 2 {
		t.Fatalf("chat list %d %s", code, out)
	}
	reviewChat := chats[1]
	if reviewChat.InternalKind != "review" || reviewChat.Agent != primaryAgentID || !reviewChat.Running {
		t.Fatal(reviewChat)
	}
	if code, _ := f.bearer(t, "POST", base+"/"+reviewChat.ID, `{"text":"pretend to review"}`); code == 200 {
		t.Fatal("posted to review chat")
	}
	if code, _ := f.bearer(t, "POST", "tools/call", jsonString(obj{"sessionId": chat, "toolName": "submit_review", "arguments": obj{"action": "none"}})); code == 200 {
		t.Fatal("public submit_review")
	}
	unblock()
	for end := time.Now().Add(5 * time.Second); ; {
		r, err := getReceipt(ctx, f.db, "local", "review_"+first.Run)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status == "DONE" {
			if r.ReviewOutcome != "saved" || attempts.Load() != 2 {
				t.Fatal(r.ReviewOutcome, attempts.Load())
			}
			break
		}
		if r.Status == "FAILED" || time.Now().After(end) {
			t.Fatalf("review %s %s", r.Status, r.Error)
		}
		time.Sleep(5 * time.Millisecond)
	}
	var count int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM harness_changes WHERE owner='local' AND agent=$1", primaryAgentID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("changes %d %v", count, err)
	}
	code, out := f.bearer(t, "GET", base+"/"+reviewChat.ID+"/history/before?limit=20", "")
	if code != 200 || !strings.Contains(string(out), "Explicit preference") || !strings.Contains(string(out), "Retrying review") {
		t.Fatalf("missing review audit %s", out)
	}
}

func TestReviewWaitsForExternalDelivery(t *testing.T) {
	ctx := t.Context()
	f := newAuthFixture(t)
	if err := f.s.ensurePrimaryAgent(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		c, err := newConversation(ctx, tx, "local", primaryAgentID, "Feishu")
		if err != nil {
			return err
		}
		r := receipt{ID: "external", Run: "external", Agent: primaryAgentID, Session: c.ID, Source: "FEISHU", Text: "Question"}
		if err = enqueue(ctx, tx, "local", r); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status='DONE',answer='Answer' WHERE id='external'")
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE harness_problems SET answered_run=root WHERE root='external'")
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO harness_reply_target(owner,id,app,recipient) VALUES('local','external','app','recipient')")
		if err != nil {
			return err
		}
		j := job{Request: submission{Run: r.Run, Session: c.ID}}
		return record(ctx, tx, "local", j, "turn", model.Message{Role: "assistant", Content: "Answer"}, obj{})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		delivered bool
		issue     string
		want      int
	}{{false, "", 0}, {true, "changed recipient", 0}, {true, "", 1}} {
		if _, err = f.db.Exec("UPDATE harness_reply_target SET delivered=$1,problem=$2 WHERE id='external'", tc.delivered, tc.issue); err != nil {
			t.Fatal(err)
		}
		if err = f.s.queueFinishedReviews(ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		if err = f.db.QueryRow("SELECT COUNT(*) FROM harness_review_chats").Scan(&n); err != nil || n != tc.want {
			t.Fatalf("got %d, want %d: %v", n, tc.want, err)
		}
	}
}
