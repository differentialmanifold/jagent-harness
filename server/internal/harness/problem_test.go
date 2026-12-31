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

func TestPlainReplyWithoutLearning(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "false")
	f, j := responseFixture(t, false, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Choice string `json:"tool_choice"`
			Tools  []struct{ Function model.Tool }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Choice == "required" {
			t.Error("unexpected mandatory tool call")
		}
		for _, tool := range req.Tools {
			if tool.Function.Name == "reply_to_user" {
				t.Error("structured reply enabled without learning")
			}
		}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Content: "Done"}}}})
	})
	res, err := f.s.advance("local", j, j.Request.Messages)
	if err != nil || res.Answer != "Done" {
		t.Fatal("expected plain reply", res, err)
	}
}

func TestLookupsAndFailedActionsSkipReview(t *testing.T) {
	var calls atomic.Int32
	f, j := responseFixture(t, false, func(w http.ResponseWriter, r *http.Request) {
		msg := model.Message{Role: "assistant", Content: "The schedule could not be created."}
		if calls.Add(1) == 1 {
			msg.Content = nil
			msg.Calls = []model.Call{
				{ID: "wiki", Type: "function", Function: model.Function{Name: "memory", Arguments: `{"action":"read"}`}},
				{ID: "skills", Type: "function", Function: model.Function{Name: "skills", Arguments: `{"action":"list"}`}},
				{ID: "list", Type: "function", Function: model.Function{Name: "schedules", Arguments: `{"action":"list"}`}},
				{ID: "invalid", Type: "function", Function: model.Function{Name: "schedules", Arguments: `{"action":"create","task":{}}`}},
			}
		}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": msg}}})
	})
	res, err := f.s.advance("local", j, j.Request.Messages)
	if err != nil || res.Status != "COMPLETED" || res.executed || calls.Load() != 2 {
		t.Fatalf("unexpected result %+v, requests %d, error %v", res, calls.Load(), err)
	}
}

func TestReviewAfterExecutionAcrossClarification(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "true")
	ctx := t.Context()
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
		var names []string
		for _, tool := range q.Tools {
			names = append(names, tool.Function.Name)
		}
		if !slices.Contains(names, "submit_review") {
			if q.Choice == "required" || slices.Contains(names, "reply_to_user") {
				t.Error("ordinary replies should be free text")
			}
			last := q.Messages[len(q.Messages)-1]
			msg := model.Message{Role: "assistant", Content: "What format do you need?"}
			switch {
			case messageText(last) == "Always use CSV":
				msg.Content = nil
				msg.Calls = []model.Call{{ID: "schedule", Type: "function", Function: model.Function{
					Name: "schedules", Arguments: `{"action":"create","task":{"title":"Export","prompt":"Export as CSV","cron":"0 9 * * *","enabled":false}}`,
				}}}
			case last.CallID == "schedule":
				msg.Content = "Created the paused CSV export schedule."
			case messageText(last) == "unrelated marker":
				msg.Content = `{"userReply":null}`
			}
			json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": msg}}})
			return
		}
		var data struct {
			PriorExchanges []obj
			Evidence       []obj
		}
		if err := json.Unmarshal([]byte(messageText(q.Messages[1])), &data); err != nil || len(data.Evidence) < 2 {
			t.Errorf("review evidence %v: %v", data, err)
			return
		}
		request, reply := data.Evidence[0], data.Evidence[len(data.Evidence)-1]
		wantTools := []string{"submit_review"}
		if request["content"] == "Always use CSV" {
			wantTools = append(wantTools, "inspect_review")
		}
		if !slices.Equal(names, wantTools) || q.Choice != "required" {
			t.Errorf("review tools %v, choice %q", names, q.Choice)
		}
		if request["source"] != "request" || reply["source"] != "reply" {
			t.Errorf("missing request or reply: %v", data.Evidence)
		}
		if request["content"] == "Create a paused export schedule for 9 AM daily" && len(data.PriorExchanges) != 0 {
			t.Error("later turns leaked into an earlier review")
		}
		args := obj{"action": "unresolved", "reason": "Waiting for clarification"}
		if request["content"] == "Always use CSV" {
			if len(data.PriorExchanges) != 10 || data.PriorExchanges[0]["question"] != "Create a paused export schedule for 9 AM daily" ||
				data.PriorExchanges[0]["reply"] != "What format do you need?" || data.PriorExchanges[1]["question"] != "unrelated marker" ||
				data.PriorExchanges[1]["evidenceRef"] != nil || reply["content"] != "Created the paused CSV export schedule." ||
				len(data.Evidence) != 3 || data.Evidence[1]["toolName"] != "schedules" || data.Evidence[1]["status"] != "SUCCEEDED" || data.Evidence[1]["content"] != nil {
				t.Errorf("incorrect follow-up evidence %v", data)
			}
			args = obj{"action": "memory.add", "category": "preference", "content": "CSV exports", "evidenceRef": request["evidenceRef"], "reason": "Explicit preference", "futureUse": "Default future exports to CSV to avoid asking for the format again."}
			if attempts.Add(1) == 1 {
				close(reviewStarted)
				select {
				case <-releaseReview:
				case <-r.Context().Done():
					return
				}
				args["evidenceRef"] = 999
			}
		}
		msg := model.Message{Role: "assistant", Calls: []model.Call{{ID: "call", Type: "function", Function: model.Function{Name: "submit_review", Arguments: jsonString(args)}}}}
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
	wait := func(id string) receipt {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			r, err := getReceipt(ctx, f.db, "local", id)
			if err != nil && err != sql.ErrNoRows {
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
	send := func(id, text string) receipt {
		t.Helper()
		code, data := f.bearer(t, "POST", base+"/"+chat, jsonString(obj{"messageId": id, "text": text}))
		if code != 200 {
			t.Fatalf("send %d %s", code, data)
		}
		return wait(id)
	}
	first := send("first", "Create a paused export schedule for 9 AM daily")
	side := send("side", "unrelated marker")
	if side.Answer != `{"userReply":null}` {
		t.Fatal("direct JSON response was misinterpreted as a background signal")
	}
	// The original goal must survive more than six clarifications.
	for range 8 {
		send(store.Secret("extra_"), "Another detail")
	}
	clarified := send("clarify", "Always use CSV")
	if clarified.Answer != "Created the paused CSV export schedule." {
		t.Fatal(clarified)
	}
	select {
	case <-reviewStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("no background review")
	}
	// The reviewer is blocked on its model. The foreground session still runs.
	next := send("separate", "Next question")
	for _, run := range []string{first.Run, side.Run} {
		if _, err := getReceipt(ctx, f.db, "local", "review_"+run); err != sql.ErrNoRows {
			t.Fatalf("chat without execution generated a review for %s: %v", run, err)
		}
	}
	pending, err := getReceipt(ctx, f.db, "local", "review_"+clarified.Run)
	if err != nil {
		t.Fatal(err)
	}
	reviewChat, err := getConversation(ctx, f.db, "local", primaryAgentID, pending.Session)
	if err != nil {
		t.Fatal(err)
	}
	if reviewChat.InternalKind != "review" || reviewChat.Agent != primaryAgentID || !reviewChat.Running {
		t.Fatal(reviewChat)
	}
	if code, _ := f.bearer(t, "POST", base+"/"+reviewChat.ID, `{"text":"pretend to review"}`); code == 200 {
		t.Fatal("posted to review chat")
	}
	for _, name := range []string{"submit_review", "inspect_review"} {
		if code, _ := f.bearer(t, "POST", "tools/call", jsonString(obj{"sessionId": chat, "toolName": name, "arguments": obj{"action": "none"}})); code == 200 {
			t.Fatal("public", name)
		}
	}
	unblock()
	if r := wait(pending.ID); r.ReviewOutcome != "saved" || attempts.Load() != 2 {
		t.Fatal(r.ReviewOutcome, attempts.Load())
	}
	err = store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		prior, err := priorExchanges(ctx, tx, "local", chat, next.Run)
		if len(prior) != 0 {
			t.Errorf("saved review did not close the previous task: %v", prior)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM harness_changes WHERE owner='local' AND agent=$1", primaryAgentID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("changes %d %v", count, err)
	}
	code, out := f.bearer(t, "GET", base+"/"+reviewChat.ID+"/history/before?limit=20", "")
	if code != 200 || !strings.Contains(string(out), "Explicit preference") || !strings.Contains(string(out), "Retrying review") {
		t.Fatalf("missing review audit %s", out)
	}
	code, out = f.bearer(t, "POST", "personal/agents/agent_primary/reviews", jsonString(obj{"sessionId": chat, "runId": first.Run}))
	var manual struct{ ID string }
	if code != 200 || json.Unmarshal(out, &manual) != nil || manual.ID == "" {
		t.Fatalf("manual review %d %s", code, out)
	}
	if r := wait(manual.ID); r.ReviewOutcome != "unresolved" || r.Review.RootRun != first.Run {
		t.Fatal(r)
	}
}

func TestReviewWaitsForScheduledCheckAndExternalDelivery(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "true")
	ctx := t.Context()
	db, _ := replicaDB(t)
	s := &Server{db: db}
	if err := s.ensurePrimaryAgent(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
		c, err := newConversation(ctx, tx, "local", primaryAgentID, "Feishu")
		if err != nil {
			return err
		}
		r := receipt{ID: "external", Run: "external", Agent: primaryAgentID, Session: c.ID, Source: "FEISHU", Text: "Question"}
		if err = enqueue(ctx, tx, "local", r); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status='RUNNING' WHERE id='external'"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO harness_reply_target(owner,id,app,recipient,delivered) VALUES('local','external','app','recipient',true)"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO harness_tasks(owner,id,agent,conversation,revision,due,body)
 VALUES('local','task',$1,$2,1,$3,'{}')`, r.Agent, c.ID, now()+60000); err != nil {
			return err
		}
		if err = linkWork(ctx, tx, "local", c.ID, r.Run, "task"); err != nil {
			return err
		}
		if err = inheritReply(ctx, tx, "local", r.Run, "task"); err != nil {
			return err
		}
		j := job{Agent: r.Agent, Request: submission{Run: r.Run, Session: c.ID}}
		if err := record(ctx, tx, "local", j, "turn", model.Message{Role: "user", Content: r.Text}, obj{}); err != nil {
			return err
		}
		if err = record(ctx, tx, "local", j, "turn", model.Message{Role: "assistant", Content: "Checking"}, obj{}); err != nil {
			return err
		}
		if err = s.onFinished(ctx, tx, "local", j, response{Status: "COMPLETED", Answer: "Checking"}); err != nil {
			return err
		}
		if _, err = reviewRequestRoot(ctx, tx, "local", r.Agent, c.ID, ""); err == nil {
			t.Error("progress before a scheduled check was eligible")
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_tasks SET due=0 WHERE id='task'"); err != nil {
			return err
		}
		check := receipt{ID: "callback", Run: "callback", Agent: r.Agent, Session: c.ID, Source: "CHECK", Parent: "task"}
		if err = enqueue(ctx, tx, "local", check); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status='RUNNING' WHERE id='callback'"); err != nil {
			return err
		}
		j.Request.Run = check.Run
		if err = record(ctx, tx, "local", j, "check", model.Message{Role: "assistant", Content: "Answer"}, obj{}); err != nil {
			return err
		}
		return s.onFinished(ctx, tx, "local", j, response{Status: "COMPLETED", Answer: "Answer"})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		delivered bool
		issue     string
		want      int
	}{{false, "", 0}, {true, "changed recipient", 0}, {true, "", 1}} {
		if _, err = db.Exec("UPDATE harness_reply_target SET delivered=$1,problem=$2 WHERE id='callback'", tc.delivered, tc.issue); err != nil {
			t.Fatal(err)
		}
		if err = s.queueReviews(ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		if err = db.QueryRow("SELECT COUNT(*) FROM harness_review_chats").Scan(&n); err != nil || n != tc.want {
			t.Fatalf("got %d, want %d: %v", n, tc.want, err)
		}
	}
}

func TestReviewOnlyWhenConversationIsIdle(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "true")
	ctx := t.Context()
	db, open := replicaDB(t)
	s := &Server{db: db, worker: testWorker(t, db)}
	if err := s.ensurePrimaryAgent(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	var chat string
	if err := db.QueryRow("SELECT id FROM harness_conversations WHERE owner='local'").Scan(&chat); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(id, answer string, work bool) {
		t.Helper()
		err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
			r := receipt{ID: id, Run: id, Session: chat, Agent: primaryAgentID, Text: id, Source: "USER"}
			if err := enqueue(ctx, tx, "local", r); err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE harness_inbox SET status='RUNNING' WHERE id=$1", id); err != nil {
				return err
			}
			j := job{Agent: r.Agent, Request: submission{Session: chat, Run: id}}
			if err := record(ctx, tx, "local", j, id, model.Message{Role: "user", Content: id}, nil); err != nil {
				return err
			}
			if err := record(ctx, tx, "local", j, id, model.Message{Role: "assistant", Content: answer}, nil); err != nil {
				return err
			}
			return s.onFinished(ctx, tx, "local", j, response{Status: "COMPLETED", Answer: answer, executed: work})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	queue := func(want int) {
		t.Helper()
		if err := s.queueReviews(ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM harness_review_chats").Scan(&n); err != nil || n != want {
			t.Fatalf("got %d reviews, want %d: %v", n, want, err)
		}
	}
	finish := func(root, action string) *reviewEvidence {
		t.Helper()
		r, err := getReceipt(ctx, db, "local", "review_"+root)
		if err != nil {
			t.Fatal(err)
		}
		if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
			return s.claimDecision(ctx, tx, "local", r)
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.finishReview(ctx, "local", primaryAgentID, r, obj{"action": action}); err != nil {
			t.Fatal(err)
		}
		return r.Review
	}

	reply("original", "first result", true)
	exec(`INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run)
 VALUES('local','busy',$1,$2,'USER','{}','PENDING','','',0,'busy')`, primaryAgentID, chat)
	queue(0)
	for _, status := range []string{"RUNNING", "WAITING_REPAIR"} {
		exec("UPDATE harness_inbox SET status=$1 WHERE id='busy'", status)
		queue(0)
	}
	exec("DELETE FROM harness_inbox WHERE id='busy'")
	exec("INSERT INTO harness_delegations VALUES('local','child',$1,$2,'',true)", primaryAgentID, chat)
	queue(0)
	exec("DELETE FROM harness_delegations WHERE run='child'")
	exec("INSERT INTO harness_tasks VALUES('local','check',$1,$2,1,$3,'{}')", primaryAgentID, chat, now()+60000)
	queue(0)
	exec("UPDATE harness_tasks SET due=0 WHERE id='check'")

	reply("second", "second result", true)
	reply("follow-up", "latest reply", false)
	// Both replicas see the same idle conversation and outstanding work.
	peer := &Server{db: open()}
	results := make(chan error, 2)
	go func() { results <- s.queueReviews(ctx) }()
	go func() { results <- peer.queueReviews(ctx) }()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	queue(1)
	reply("more", "answer after the snapshot", true)
	queue(1) // A pending Review must commit its boundary before the next one.
	first := finish("follow-up", "none")
	if len(first.Messages) != 6 || len(first.Prior) != 2 {
		t.Fatalf("missing grouped work: %+v", first)
	}
	queue(2)
	if got := finish("more", "unresolved"); len(got.Prior) != 0 {
		t.Fatalf("previous task crossed a resolved boundary: %v", got.Prior)
	}
	queue(2)
	for range 32 {
		reply(store.Secret("detail_"), strings.Repeat("a", 600), false)
	}
	reply("last-detail", "last clarification", false)
	reply("final", "final result", true)
	queue(3)
	prior := finish("final", "none").Prior
	if len(prior) <= 6 || len(prior) >= 34 || prior[0]["question"] != "more" || prior[len(prior)-1]["question"] != "last-detail" {
		t.Fatalf("lost the beginning or end of an unresolved task: %d exchanges", len(prior))
	}
	queue(3)
}
