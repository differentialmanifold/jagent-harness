package harness

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func TestNightlyWikiLifecycle(t *testing.T) {
	const insights = "Verify a change against an independent observation."
	const fact = "The staging observatory uses an optical clock."
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Messages []model.Message
			Tools    []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		if len(q.Tools) != 1 || !strings.Contains(string(q.Tools[0]), dreamTool.Name) || len(q.Messages) != 2 || messageText(q.Messages[0]) != dreamPrompt {
			t.Error("unexpected dream context")
			return
		}
		var input struct{ WikiEntries []wiki.Entry }
		if err := json.Unmarshal([]byte(messageText(q.Messages[1])), &input); err != nil || len(input.WikiEntries) != 1 || !strings.Contains(input.WikiEntries[0].Content, fact) {
			t.Error("incorrect wiki scope")
			return
		}
		args := obj{"insights": insights, "entries": []obj{{"id": input.WikiEntries[0].ID, "topic": "Calibration", "keywords": []string{"stargazer", "optics"}}}}
		reply := model.Message{Role: "assistant", Calls: []model.Call{{ID: "dream", Type: "function", Function: model.Function{Name: dreamTool.Name, Arguments: jsonString(args)}}}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": reply}}})
	}))
	defer provider.Close()
	ctx := t.Context()
	f := newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test", Window: 128000, Attempts: 1}, HTTP: provider.Client()})
	const owner = "local"
	if err := f.s.ensureMain(ctx, owner); err != nil {
		t.Fatal(err)
	}
	edit := obj{"action": "memory.add", "category": "fact", "content": fact, "keywords": []string{"stargazer"}, "revision": 1, "reason": "Observed on site"}
	if code, body := f.bearer(t, "POST", "personal/agents/mainbot/knowledge", jsonString(edit)); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	raw, err := getProfile(ctx, f.db, owner, mainbot)
	if err != nil || raw.Memory != "" {
		t.Fatal("wiki text stored in profile", err)
	}
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		return wiki.Put(ctx, tx, "other", wiki.Entry{Agent: mainbot, ID: "private", Content: "private details"}, true)
	}); err != nil {
		t.Fatal(err)
	}
	const day = "2030-01-01"
	if err := f.s.queueDreams(ctx, day); err != nil {
		t.Fatal(err)
	}
	f.s.signal("personal-work")
	var receiptID string
	if err := f.db.QueryRow("SELECT id FROM harness_inbox WHERE owner=$1 AND source=$2", owner, dreamSource).Scan(&receiptID); err != nil {
		t.Fatal(err)
	}
	var dream receipt
	for until := time.Now().Add(5 * time.Second); ; {
		dream, err = getReceipt(ctx, f.db, owner, receiptID)
		if err != nil {
			t.Fatal(err)
		}
		if dream.Status == "DONE" {
			break
		}
		if dream.Status == "FAILED" || time.Now().After(until) {
			t.Fatalf("dream %s: %s", dream.Status, dream.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
	chat, err := getConversation(ctx, f.db, owner, mainbot, dream.Session)
	if err != nil || chat.InternalKind != "dream" {
		t.Fatal("missing dedicated dream chat", err)
	}
	if code, _ := f.bearer(t, "POST", "personal/agents/mainbot/conversations/"+dream.Session, `{"text":"hello"}`); code != 400 {
		t.Fatalf("dream accepted a foreground message (%d)", code)
	}
	if code, body := f.bearer(t, "GET", "personal/agents/mainbot/wiki?q=optics", ""); code != 200 || !strings.Contains(string(body), insights) || !strings.Contains(string(body), "Calibration") {
		t.Fatalf("wiki view: %d %s", code, body)
	}
	p := func(agent, query string) string {
		t.Helper()
		_, prompt, err := f.s.projectPrompt(ctx, owner, job{Agent: agent, Request: submission{Messages: []input{{Role: "user", Content: query}}}})
		if err != nil {
			t.Fatal(err)
		}
		return prompt
	}
	if prompt := p(mainbot, "What is stargazer using?"); !strings.Contains(prompt, fact) || !strings.Contains(prompt, insights) {
		t.Fatalf("missing relevant memory")
	}
	for _, agent := range []string{mainbot, ""} {
		if prompt := p(agent, "Where is Jupiter?"); strings.Contains(prompt, fact) || !strings.Contains(prompt, insights) {
			t.Fatalf("incorrect prompt for %q", agent)
		}
	}
	project, err := f.s.newProjectSession(ctx, owner, mainbot, sessionOptions{Title: "Calibration"})
	if err != nil {
		t.Fatal(err)
	}
	j := job{Request: submission{Session: project.ID, Run: "run_calibrate", Messages: []input{{Role: "user", Content: "stargazer"}}}}
	_, prompt, err := f.s.projectPrompt(ctx, owner, j)
	if err != nil || !strings.Contains(prompt, fact) || !strings.Contains(prompt, insights) {
		t.Fatal("missing project context", err)
	}
	if err = store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		return recordInput(ctx, tx, owner, j, "turn_steer", input{Role: "user", Content: "Where is Jupiter?"})
	}); err != nil {
		t.Fatal(err)
	}
	_, prompt, err = f.s.projectPrompt(ctx, owner, j)
	if err != nil || strings.Contains(prompt, fact) || !strings.Contains(prompt, insights) {
		t.Fatal("stale project context after steering", err)
	}
	if shared, err := injected(ctx, f.db, "other"); err != nil || shared != "" {
		t.Fatal("cross-owner insights", err)
	}
	if _, err := f.s.editKnowledge(ctx, owner, mainbot, "", "memory.add", "USER", obj{"content": "new note", "category": "fact", "reason": "new information", "revision": 2}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.queueDreams(ctx, day); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.db.QueryRow("SELECT count(*) FROM harness_inbox WHERE source=$1", dreamSource).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate nightly receipt %d %v", count, err)
	}
}

func TestDreamRetriesFailedAttemptSameDay(t *testing.T) {
	previous := dreamBackoff
	dreamBackoff = func(int) time.Duration { return time.Hour }
	t.Cleanup(func() { dreamBackoff = previous })
	const day = "2030-06-01"
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Messages []model.Message }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		var input struct{ WikiEntries []wiki.Entry }
		if err := json.Unmarshal([]byte(messageText(q.Messages[1])), &input); err != nil || len(input.WikiEntries) != 1 {
			t.Error("unexpected dream batch", err)
			return
		}
		n := calls.Add(1)
		var reply model.Message
		if n == 1 {
			reply = model.Message{Role: "assistant", Content: "not a submission"}
		} else {
			args := obj{"insights": "Shared after retry.", "entries": []obj{{"id": input.WikiEntries[0].ID, "topic": "Retry", "keywords": []string{"again"}}}}
			reply = model.Message{Role: "assistant", Calls: []model.Call{{ID: "dream", Type: "function", Function: model.Function{Name: dreamTool.Name, Arguments: jsonString(args)}}}}
		}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": reply}}})
	}))
	defer provider.Close()
	ctx := t.Context()
	f := newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test", Window: 128000, Attempts: 1}, HTTP: provider.Client()})
	const owner = "local"
	if err := f.s.ensureMain(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.editKnowledge(ctx, owner, mainbot, "", "memory.add", "USER", obj{"content": "Retry this fact.", "category": "fact", "reason": "needs a dream", "revision": 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.queueDreams(ctx, day); err != nil {
		t.Fatal(err)
	}
	f.s.signal("personal-work")
	var receiptID, status string
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := f.db.QueryRow("SELECT id,status FROM harness_inbox WHERE owner=$1 AND source=$2", owner, dreamSource).Scan(&receiptID, &status); err != nil {
			t.Fatal(err)
		}
		if status == "FAILED" {
			break
		}
		if status == "DONE" || time.Now().After(deadline) {
			t.Fatalf("dream status %s after %d model calls", status, calls.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if calls.Load() != 1 {
		t.Fatalf("model calls = %d, want 1", calls.Load())
	}
	var lastDay string
	if err := f.db.QueryRow("SELECT last_day FROM harness_dreams WHERE owner=$1", owner).Scan(&lastDay); err != nil || lastDay == day {
		t.Fatalf("failed dream recorded success day %q (%v)", lastDay, err)
	}
	time.Sleep(1200 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("failed dream retried without waiting: %d calls", calls.Load())
	}
	if err := f.s.queueDreams(ctx, day); err != nil {
		t.Fatal(err)
	}
	if err := f.s.retryDueDreams(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.db.QueryRow("SELECT count(*) FROM harness_inbox WHERE owner=$1 AND source=$2", owner, dreamSource).Scan(&count); err != nil || count != 1 {
		t.Fatalf("receipts = %d %v", count, err)
	}
	if err := f.db.QueryRow("SELECT status FROM harness_inbox WHERE id=$1", receiptID).Scan(&status); err != nil || status != "FAILED" {
		t.Fatalf("status during backoff = %s %v", status, err)
	}
	if _, err := f.db.Exec("UPDATE harness_dream_attempts SET attempts=$1, next_at=1 WHERE owner=$2", maxDreamAttempts, owner); err != nil {
		t.Fatal(err)
	}
	if err := f.s.retryDueDreams(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow("SELECT status FROM harness_inbox WHERE id=$1", receiptID).Scan(&status); err != nil || status != "FAILED" {
		t.Fatalf("exhausted dream status = %s %v", status, err)
	}
	if _, err := f.db.Exec("UPDATE harness_dream_attempts SET attempts=1, next_at=1 WHERE owner=$1", owner); err != nil {
		t.Fatal(err)
	}
	if err := f.s.retryDueDreams(ctx); err != nil {
		t.Fatal(err)
	}
	f.s.signal("personal-work")
	deadline = time.Now().Add(5 * time.Second)
	for {
		if err := f.db.QueryRow("SELECT status FROM harness_inbox WHERE id=$1", receiptID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "DONE" {
			break
		}
		if status == "FAILED" || time.Now().After(deadline) {
			t.Fatalf("retry status %s after %d calls", status, calls.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatalf("model calls = %d, want 2", calls.Load())
	}
	if err := f.db.QueryRow("SELECT count(*) FROM harness_inbox WHERE owner=$1 AND source=$2", owner, dreamSource).Scan(&count); err != nil || count != 1 {
		t.Fatalf("receipts after retry = %d %v", count, err)
	}
	if err := f.db.QueryRow("SELECT last_day FROM harness_dreams WHERE owner=$1", owner).Scan(&lastDay); err != nil || lastDay != day {
		t.Fatalf("success day = %q %v", lastDay, err)
	}
	if err := f.s.queueDreams(ctx, day); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow("SELECT count(*) FROM harness_inbox WHERE owner=$1 AND source=$2", owner, dreamSource).Scan(&count); err != nil || count != 1 {
		t.Fatalf("queued again after success: %d %v", count, err)
	}
}

func TestQueuedDayFailureRetriesWithoutASecondDream(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "dream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const owner, day = "acct", "2030-04-01"
	if _, err = db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES($1,'Acct',true,'x',0)", owner); err != nil {
		t.Fatal(err)
	}
	profile := agentProfile{ID: mainbot, Name: "mainbot", Disabled: []string{}}
	if _, err = db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES($1,$2,1,$3,true)", owner, mainbot, jsonString(profile)); err != nil {
		t.Fatal(err)
	}
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		return wiki.Put(ctx, tx, owner, wiki.Entry{Agent: mainbot, ID: "pending", Content: "Still waiting.", Version: 1}, true)
	}); err != nil {
		t.Fatal(err)
	}
	body := jsonString(receipt{ID: "dream_old", Run: "run_old", Agent: mainbot, Session: "ses_old", Source: dreamSource, DreamDay: day, Text: "Organize."})
	if _, err = db.Exec("INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run) VALUES($1,'dream_old',$2,'ses_old',$3,$4,'FAILED','','model failed',1,'run_old')", owner, mainbot, dreamSource, body); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO harness_dreams(owner,last_day,insights) VALUES($1,$2,'')", owner, day); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db}
	if err = s.queueDreams(ctx, day); err != nil {
		t.Fatal(err)
	}
	var count int
	var status, lastDay string
	if err = db.QueryRow("SELECT count(*), MAX(status) FROM harness_inbox WHERE owner=$1 AND source=$2", owner, dreamSource).Scan(&count, &status); err != nil || count != 1 || status != "FAILED" {
		t.Fatalf("before retry: count %d status %s %v", count, status, err)
	}
	if err = s.retryDueDreams(ctx); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT count(*), MAX(status) FROM harness_inbox WHERE owner=$1 AND source=$2", owner, dreamSource).Scan(&count, &status); err != nil || count != 1 || status != "PENDING" {
		t.Fatalf("retry reopened %d %s %v", count, status, err)
	}
	if err = db.QueryRow("SELECT last_day FROM harness_dreams WHERE owner=$1", owner).Scan(&lastDay); err != nil || lastDay == day {
		t.Fatalf("stale success day %q %v", lastDay, err)
	}
}

func TestDreamClockAndValidation(t *testing.T) {
	zone := time.FixedZone("test", 8*60*60)
	before := time.Date(2030, 2, 3, 2, 59, 59, 0, zone)
	next := nextDream(before, 3, 0)
	if next.Sub(before) != time.Second || nextDream(next, 3, 0).Day() != 4 {
		t.Fatal("unexpected nightly schedule")
	}
	docs := []wiki.Entry{{ID: "known"}}
	for _, arguments := range []string{`{}`, `{"insights":null}`, `{"insights":"test","entries":[{"id":"other","topic":"test","keywords":[]}]}`, `{"insights":"x","extra":true}`} {
		msg := model.Message{Calls: []model.Call{{Function: model.Function{Name: dreamTool.Name, Arguments: arguments}}}}
		if _, err := parseDream(msg, docs); err == nil {
			t.Errorf("accepted invalid dream %s", arguments)
		}
	}
}

func TestDreamSynthesizesWholeLongEntry(t *testing.T) {
	const marker = "Only the final paragraph has this conclusion."
	var text strings.Builder
	requests := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Messages []model.Message }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		var input struct {
			WikiEntries      []wiki.Entry
			PreviousInsights string
		}
		if err := json.Unmarshal([]byte(messageText(q.Messages[1])), &input); err != nil || len(input.WikiEntries) != 1 {
			t.Error("invalid dream batch", err)
			return
		}
		part := input.WikiEntries[0]
		text.WriteString(part.Content)
		requests++
		insights := "Provisional guidance"
		if requests > 1 && input.PreviousInsights != insights {
			t.Error("lost earlier synthesis")
		}
		if strings.Contains(part.Content, marker) {
			insights = "Final guidance"
		}
		reply := model.Message{Role: "assistant", Calls: []model.Call{{ID: "dream", Type: "function", Function: model.Function{Name: dreamTool.Name, Arguments: jsonString(obj{"insights": insights})}}}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": reply}}})
	}))
	client := model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test", Window: 1800, Attempts: 1}, HTTP: provider.Client()}
	doc := wiki.Entry{ID: "long", Agent: mainbot, Content: strings.Repeat("核对。", 2500) + marker}
	batch, result, err := synthesize(t.Context(), client, "", []wiki.Entry{doc})
	provider.Close()
	if err != nil || requests < 2 || text.String() != doc.Content || len(batch) != 1 || *result.Insights != "Final guidance" {
		t.Fatalf("incomplete synthesis (%d requests, %v)", requests, err)
	}
}
