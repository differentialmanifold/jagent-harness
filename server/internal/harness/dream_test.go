package harness

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

func TestFailedDreamRetriesSameDay(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err = db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','Local',true,$1,0)", store.Hash("token")); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db}
	if err = s.ensureMain(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		return wiki.Put(ctx, tx, "local", wiki.Entry{Agent: mainbot, ID: "pending", Content: "Remember the tide table.", Version: 1}, true)
	}); err != nil {
		t.Fatal(err)
	}
	const day = "2030-06-02"
	slot := time.Date(2030, 6, 2, 3, 30, 0, 0, time.Local)
	if n, err := s.queueDreamsAt(ctx, day, true, slot); err != nil || n != 0 {
		t.Fatalf("retry without a failure: %d %v", n, err)
	}
	if n, err := s.queueDreamsAt(ctx, day, false, slot); err != nil || n != 1 {
		t.Fatalf("first queue %d %v", n, err)
	}
	var last string
	if err = db.QueryRow("SELECT last_day FROM harness_dreams WHERE owner='local'").Scan(&last); err != sql.ErrNoRows {
		t.Fatalf("last_day set before success: %q %v", last, err)
	}
	if n, err := s.queueDreamsAt(ctx, day, false, slot); err != nil || n != 0 {
		t.Fatalf("concurrent dream %d %v", n, err)
	}
	failAt := func(when time.Time) {
		t.Helper()
		res, err := db.Exec("UPDATE harness_inbox SET status='FAILED', error='model down', created=$1 WHERE owner='local' AND source=$2 AND status='PENDING'", when.UnixMilli(), dreamSource)
		if err != nil {
			t.Fatal(err)
		}
		n, err := res.RowsAffected()
		if err != nil || n != 1 {
			t.Fatalf("failed %d receipts: %v", n, err)
		}
	}
	failAt(slot)
	if n, err := s.queueDreamsAt(ctx, day, false, slot.Add(time.Minute)); err != nil || n != 0 {
		t.Fatalf("retried inside the backoff window: %d %v", n, err)
	}
	due := slot.Add(dreamRetryWait + time.Minute)
	if n, err := s.queueDreamsAt(ctx, day, true, due); err != nil || n != 1 {
		t.Fatalf("same-day retry %d %v", n, err)
	}
	if n, err := s.queueDreamsAt(ctx, day, false, due); err != nil || n != 0 {
		t.Fatalf("duplicate retry %d %v", n, err)
	}
	failAt(due)
	later := due.Add(dreamRetryWait + time.Minute)
	if n, err := s.queueDreamsAt(ctx, day, false, later); err != nil || n != 1 {
		t.Fatalf("second retry %d %v", n, err)
	}
	failAt(later)
	if n, err := s.queueDreamsAt(ctx, day, false, later.Add(dreamRetryWait+time.Minute)); err != nil || n != 0 {
		t.Fatalf("retry past the daily cap: %d %v", n, err)
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM harness_inbox WHERE source=$1", dreamSource).Scan(&count); err != nil || count != dreamRetryLimit {
		t.Fatalf("attempts %d %v", count, err)
	}
}

func TestFailedDreamDayIsNotFinal(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err = db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','Local',true,$1,0)", store.Hash("token")); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db}
	if err = s.ensureMain(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		return wiki.Put(ctx, tx, "local", wiki.Entry{Agent: mainbot, ID: "pending", Content: "Remember the tide table.", Version: 1}, true)
	}); err != nil {
		t.Fatal(err)
	}
	const day = "2030-06-02"
	slot := time.Date(2030, 6, 2, 3, 30, 0, 0, time.Local)
	if _, err = db.Exec("INSERT INTO harness_dreams(owner,last_day,insights) VALUES('local',$1,'old')", day); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run) VALUES('local','dream_old',$1,'ses',$2,'{}','FAILED','','model down',$3,'run_old')`, mainbot, dreamSource, slot.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if n, err := s.queueDreamsAt(ctx, day, false, slot.Add(dreamRetryWait+time.Minute)); err != nil || n != 1 {
		t.Fatalf("queued day blocked a failed dream: %d %v", n, err)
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
