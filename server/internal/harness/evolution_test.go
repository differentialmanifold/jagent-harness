package harness

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestEvolutionLocalOnly(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	if _, err := d.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('member','Member',true,'other',0)"); err != nil {
		t.Fatal(err)
	}
	local, other := d.browser("local"), d.browser("member")
	board := d.request("GET", "evolution", local, nil, 200)
	if board["enabled"] != true || board["proactive"] != false || board["retryAt"] != float64(0) {
		t.Fatal(board)
	}
	d.request("POST", "evolution", local, obj{"action": "configure", "enabled": false}, 200)
	d.request("POST", "evolution", local, obj{"action": "create", "title": "Partial result", "text": "Only one worksheet exported."}, 200)
	board = d.request("GET", "evolution", local, nil, 200)
	id := board["issues"].([]any)[0].(map[string]any)["id"].(string)
	path := "evolution/issues/" + id
	for _, p := range []string{"evolution", path} {
		for _, method := range []string{"GET", "POST"} {
			d.request(method, p, nil, nil, 401)
			d.request(method, p, map[string]string{"Authorization": "Bearer " + d.token}, nil, 401)
			d.request(method, p, other, nil, 403)
		}
	}
	d.request("POST", "evolution", local, obj{"action": "configure"}, 400)
	d.request("POST", "evolution", local, obj{"action": "review"}, 400)
	d.request("POST", path, local, obj{"action": "confirm"}, 200)
	d.request("POST", path, local, obj{"action": "verify", "text": "Regression test passed"}, 400)
	d.request("POST", path, local, obj{"action": "dismiss"}, 400)
	d.request("POST", path, local, obj{"action": "dismiss", "text": "Expected behavior"}, 200)
	d.request("POST", path, local, obj{"action": "confirm"}, 400)
	d.request("POST", path, local, obj{"action": "reopen"}, 200)
	d.request("POST", path, local, obj{"action": "comment", "text": "Reproduced"}, 200)
	thread := d.request("GET", path, local, nil, 200)
	if len(thread["entries"].([]any)) != 5 || thread["issue"].(map[string]any)["state"] != "OPEN" {
		t.Fatal(thread)
	}
	var count int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM harness_inbox WHERE source='EVOLUTION'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("disabled agent queued %d jobs: %v", count, err)
	}
}

func waitEvolution(t *testing.T, d deviceTest, condition string) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		if err := d.db.QueryRow("SELECT " + condition).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s, board %v", condition, d.request("GET", "evolution", d.browser("local"), nil, 200))
}

func TestEvolutionWorker(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "false")
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []model.Message
			Tools    []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) < 2 {
			t.Errorf("invalid request: %v", err)
			w.WriteHeader(400)
			return
		}
		var input struct {
			Assignment evolutionEntry
			Tasks      []evolutionObservation
		}
		raw := req.Messages[1].Content.(string)
		if err := json.Unmarshal([]byte(raw), &input); err != nil || strings.Contains(raw, "private-") {
			t.Errorf("bad assignment %s: %v", raw, err)
		}
		if calls.Add(1) == 1 {
			http.Error(w, "private-provider", 503)
			return
		}
		name, result := "submit_evolution", obj{"summary": "More evidence required."}
		switch input.Assignment.Kind {
		case "incident":
			if len(input.Tasks) != 1 || input.Tasks[0].Status != "FAILED" || !strings.Contains(raw, "model returned HTTP 503") {
				t.Errorf("missing outcome %s", raw)
				w.WriteHeader(400)
				return
			}
			ref := input.Tasks[0].Ref
			if len(req.Messages) == 2 {
				name, result = "inspect_task", obj{"ref": ref}
			} else {
				if !strings.Contains(jsonString(req.Messages[3]), "steps") {
					t.Error("missing task details")
				}
				result["findings"] = []obj{{"title": "Lost report", "category": "Recovery", "evidence": "No reply", "cause": "Missing retry", "proposal": "Preserve report", "check": "Replay after outage", "refs": []string{ref}}}
			}
		case "critique":
			if len(input.Tasks) != 0 || len(req.Tools) != 1 {
				t.Error("reviewer received private history or inspection tools")
			}
			result["summary"] = "Consider a gateway timeout."
		case "counterargument":
			if !strings.Contains(raw, "gateway timeout") {
				t.Error("lost second opinion")
			}
		case "verify":
			result["decision"] = "unresolved"
			if input.Assignment.Text == "Replay test passed" {
				result = obj{"decision": "verified", "summary": "The replay test reproduces and resolves the original failure."}
			}
		case "research":
			result["summary"] = "Study delivery retries next."
		default:
			t.Errorf("unexpected assignment %+v", input.Assignment)
		}
		call := model.Call{ID: "call", Type: "function", Function: model.Function{Name: name, Arguments: jsonString(result)}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Calls: []model.Call{call}}, "finish_reason": "tool_calls"}}})
	}))
	t.Cleanup(provider.Close)
	d := deviceTest{newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test", Attempts: 1}, HTTP: provider.Client()}), t}
	local := d.browser("local")
	exec := func(query string) {
		t.Helper()
		if _, err := d.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run)
	 VALUES('private-member','private-id','agent_primary','private-chat','USER','{"text":"Export CSV token=private-key"}','FAILED','','model returned HTTP 503',1,'private-run')`)
	enable := obj{"action": "configure", "enabled": true}
	d.request("POST", "evolution", local, enable, 200)
	waitEvolution(t, d, `(SELECT retry_at>0 FROM harness_evolution) AND NOT EXISTS(SELECT 1 FROM harness_evolution_seen) AND EXISTS(SELECT 1 FROM harness_inbox WHERE source='EVOLUTION' AND status='PENDING')`)
	exec("UPDATE harness_evolution SET retry_at=0")
	d.s.signal("personal-work")
	waitEvolution(t, d, `EXISTS(SELECT 1 FROM harness_evolution_seen WHERE owner='private-member')`)
	board := d.request("GET", "evolution", local, nil, 200)
	if strings.Contains(jsonString(board), "private-") || len(board["issues"].([]any)) != 1 {
		t.Fatal(board)
	}
	id := board["issues"].([]any)[0].(map[string]any)["id"].(string)
	path := "evolution/issues/" + id
	d.request("POST", path, local, obj{"action": "critique"}, 200)
	waitEvolution(t, d, `EXISTS(SELECT 1 FROM harness_evolution_entries WHERE kind='analysis')`)
	d.request("POST", path, local, obj{"action": "confirm"}, 200)
	d.request("POST", path, local, obj{"action": "verify", "text": "Fixed"}, 200)
	waitEvolution(t, d, `EXISTS(SELECT 1 FROM harness_evolution_issues WHERE state='CONFIRMED')`)
	d.request("POST", path, local, obj{"action": "verify", "text": "Replay test passed"}, 200)
	waitEvolution(t, d, `EXISTS(SELECT 1 FROM harness_evolution_issues WHERE state='CLOSED' AND resolution LIKE 'Verified.%')`)
	d.request("POST", "evolution", local, obj{"action": "research", "text": "Study task delivery"}, 200)
	if err := d.s.personalTick(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	waitEvolution(t, d, `NOT EXISTS(SELECT 1 FROM harness_inbox WHERE source='EVOLUTION' AND status<>'DONE')`)
	// Changing a personal model must not redirect cross-account evidence.
	exec(`INSERT INTO harness_models(owner,revision,content) VALUES ('local',1,
	 '{"defaultModelId":"new","models":[{"id":"new","model":"replacement","enabled":true}]}')`)
	d.request("POST", "evolution", local, enable, 200)
	d.request("POST", "evolution", local, obj{"action": "research", "text": "Research again"}, 200)
	waitEvolution(t, d, `(SELECT NOT enabled FROM harness_evolution) AND EXISTS(SELECT 1 FROM harness_inbox WHERE source='EVOLUTION' AND status='PENDING')`)
	if calls.Load() != 8 {
		t.Fatalf("unexpected model calls %d", calls.Load())
	}
	d.request("POST", "evolution", local, enable, 200)
	waitEvolution(t, d, `NOT EXISTS(SELECT 1 FROM harness_inbox WHERE source='EVOLUTION' AND status<>'DONE')`)
	board = d.request("GET", "evolution", local, nil, 200)
	if calls.Load() != 9 || len(board["research"].([]any)) != 4 {
		t.Fatal(board)
	}
}

func TestEvolutionIssueHistory(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	local := d.browser("local")
	d.request("POST", "evolution", local, obj{"action": "create", "title": "Conversion", "text": "Missing the second sheet."}, 200)
	board := d.request("GET", "evolution", local, nil, 200)
	id := board["issues"].([]any)[0].(map[string]any)["id"].(string)
	path := "evolution/issues/" + id
	for range 20 {
		d.request("POST", path, local, obj{"action": "comment", "text": "More context."}, 200)
	}
	var r receipt
	if err := d.db.QueryRow("SELECT id FROM harness_evolution_entries WHERE issue=$1 ORDER BY created DESC LIMIT 1", id).Scan(&r.ID); err != nil {
		t.Fatal(err)
	}
	job, err := d.s.evolutionJob(t.Context(), r)
	if err != nil || len(job.History) != 16 || job.History[15].Text != "Missing the second sheet." {
		t.Fatalf("lost original report: %v %v", job.History, err)
	}
	d.request("POST", path, local, obj{"action": "dismiss", "text": "As designed."}, 200)
	d.request("POST", path, local, obj{"action": "reopen"}, 200)
	if issue, err := job.Task.activeIssue(t.Context(), d.db); err != nil || issue != nil {
		t.Fatalf("stale work can affect reopened issue: %v %v", issue, err)
	}
}

func TestEvolutionResearchScheduling(t *testing.T) {
	db, open := replicaDB(t)
	a, b := &Server{db: db}, &Server{db: open()}
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want int) {
		t.Helper()
		var wg sync.WaitGroup
		for _, s := range []*Server{a, b} {
			wg.Go(func() {
				if err := s.queueEvolution(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		var got int
		if err := db.QueryRow("SELECT COUNT(*) FROM harness_inbox WHERE source='EVOLUTION'").Scan(&got); err != nil || got != want {
			t.Fatalf("queued %d jobs, want %d: %v", got, want, err)
		}
	}
	check(0)
	exec("INSERT INTO harness_agent_settings(owner,proactive) VALUES('local',true)")
	check(1)
	exec("UPDATE harness_inbox SET status='DONE'")
	check(1)
	// Only replica B has restarted on the new build.
	a.Source.Digest, b.Source.Digest = "build1", "build2"
	exec("UPDATE harness_evolution SET revision='build1'")
	if err := b.recordEvolutionBuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	check(2)
	exec("UPDATE harness_inbox SET status='DONE'")
	check(2)
	exec("UPDATE harness_evolution SET study_at=1")
	check(3)
}

func TestEvolutionSource(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, err := z.Create("server/example.go")
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("package example"))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	s := Server{Source: Source{Archive: buf.Bytes()}}
	if s.evolutionSourceText("", "example") != "server/example.go" || s.evolutionSourceText("server/example.go", "package") != "package example" || s.evolutionSourceText("../../go.mod", "") != "No matching source file." {
		t.Fatal("source lookup must be confined to the packaged archive")
	}
}

func TestEvolutionFindingReferences(t *testing.T) {
	job := evolutionJob{Tasks: []evolutionObservation{{Ref: "reported"}}}
	finding := evolutionFinding{Title: "Missing sheet", Category: "Conversion", Evidence: "One sheet of two", Cause: "Wrong range", Proposal: "Export workbook", Check: "Inspect both sheets"}
	for _, refs := range [][]string{nil, {"unknown"}, {"reported", "reported"}, {"reported"}} {
		finding.Refs = refs
		request := evolutionResult{Summary: "Partial export", Findings: []evolutionFinding{finding}}
		_, err := job.submission(model.Call{Function: model.Function{Arguments: jsonString(request)}})
		if (err == nil) != (len(refs) == 1 && refs[0] == "reported") {
			t.Errorf("unexpected result for %v: %v", refs, err)
		}
	}
}

func TestEvolutionDrainsConversations(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "false")
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []model.Message }
		var input struct {
			Assignment     evolutionEntry
			Tasks          []evolutionObservation
			PriorExchanges []obj
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) < 2 {
			t.Errorf("invalid model request: %v", err)
			w.WriteHeader(400)
			return
		}
		if err := json.Unmarshal([]byte(req.Messages[1].Content.(string)), &input); err != nil {
			t.Error(err)
		}
		tasks := input.Tasks
		switch n := calls.Add(1); n {
		case 1:
			if input.Assignment.Text != "Manual research" {
				t.Errorf("manual request should go first: %+v", input.Assignment)
			}
		case 2:
			if len(tasks) != 8 || tasks[0].Request != "Turn 0" || tasks[7].Request != "Turn 7" {
				t.Errorf("lost conversation order: %+v", tasks)
			}
		case 3:
			if len(tasks) != 1 || tasks[0].Request != "Other conversation" || len(input.PriorExchanges) > 0 {
				t.Errorf("unexpected evidence: %+v", input)
			}
		case 4:
			if len(tasks) != 1 || tasks[0].Request != "Turn 8" || !strings.Contains(jsonString(input.PriorExchanges), "Turn 7") {
				t.Errorf("missing follow-up context: %+v", input)
			}
		case 12:
			if input.Assignment.Kind != "research" || input.Assignment.Author != "Harness" {
				t.Errorf("expected scheduled research last: %+v", input.Assignment)
			}
		default:
			if n > 12 || len(tasks) != 1 || tasks[0].Status != "FAILED" {
				t.Errorf("unexpected job %d: %+v", n, input)
			}
		}
		call := model.Call{ID: "submit", Type: "function", Function: model.Function{Name: "submit_evolution", Arguments: `{"summary":"No issue."}`}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Calls: []model.Call{call}}, "finish_reason": "tool_calls"}}})
	}))
	t.Cleanup(provider.Close)
	d := deviceTest{newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test"}, HTTP: provider.Client()}), t}
	local := d.browser("local")
	seed := func(owner, session, text, status string, created int) {
		t.Helper()
		_, err := d.db.Exec(`INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run)
		VALUES($1,$2,'agent_primary',$3,'USER',$4,$5,'','',$6,$2)`, owner, fmt.Sprint(created), session, jsonString(obj{"text": text}), status, created)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range 9 {
		seed("local", "chat", fmt.Sprintf("Turn %d", i), "DONE", 2*i)
	}
	seed("local", "second", "Other conversation", "FAILED", 1)
	for i := range 7 {
		seed("other", fmt.Sprint(i), "Failure", "FAILED", 20+i)
	}

	// Start with a pending automatic review and a manual request during a provider cooldown.
	if err := store.Transaction(t.Context(), d.db, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE harness_evolution SET retry_at=$1,study_at=1", now()+60000); err != nil {
			return err
		}
		return addEvolutionEntry(t.Context(), tx, "", "Harness", "review", "Automatic review", true)
	}); err != nil {
		t.Fatal(err)
	}
	d.request("POST", "evolution", local, obj{"action": "configure", "enabled": true, "proactive": true}, 200)
	d.request("POST", "evolution", local, obj{"action": "research", "text": "Manual research"}, 200)
	if _, err := d.db.Exec("UPDATE harness_evolution SET retry_at=0"); err != nil {
		t.Fatal(err)
	}
	d.s.signal("personal-work")
	waitEvolution(t, d, `(SELECT COUNT(*)=17 FROM harness_evolution_seen) AND (SELECT COUNT(*)=12 FROM harness_inbox WHERE source='EVOLUTION' AND status='DONE')`)

	// No periodic wake, manual review or empty batch should spend another call.
	d.request("POST", "evolution", local, obj{"action": "review"}, 200)
	waitEvolution(t, d, `NOT EXISTS(SELECT 1 FROM harness_inbox WHERE source='EVOLUTION' AND status<>'DONE')`)
	board := d.request("GET", "evolution", local, nil, 200)
	if calls.Load() != 12 || board["proactive"] != true {
		t.Fatalf("calls %d, board %v", calls.Load(), board)
	}
}

func TestEvolutionWaitsForQuota(t *testing.T) {
	var calls atomic.Int32
	var retryAfter atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n := calls.Add(1); n {
		case 1, 3:
			retryAfter.Store(now() + 1000)
			if n == 1 {
				w.Header().Set("Retry-After", "1")
			}
			http.Error(w, "private quota details", http.StatusTooManyRequests)
			return
		}
		if now() < retryAfter.Load() {
			t.Error("retried before the provider's deadline")
		}
		call := model.Call{ID: "submit", Type: "function", Function: model.Function{Name: "submit_evolution", Arguments: `{"summary":"Completed after reset"}`}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Calls: []model.Call{call}}}}})
	}))
	t.Cleanup(provider.Close)
	d := deviceTest{newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test", Attempts: 3}, HTTP: provider.Client()}), t}
	local := d.browser("local")
	d.request("POST", "evolution", local, obj{"action": "create", "title": "Dropped stream", "text": "Unexpected EOF"}, 200)
	waitEvolution(t, d, `(SELECT retry_at>0 FROM harness_evolution) AND EXISTS(SELECT 1 FROM harness_inbox WHERE source='EVOLUTION' AND status='PENDING')`)
	// Editing settings must not clear the provider wait.
	d.request("POST", "evolution", local, obj{"action": "configure", "enabled": true, "proactive": false}, 200)
	board := d.request("GET", "evolution", local, nil, 200)
	if int64(board["retryAt"].(float64)) < retryAfter.Load() || strings.Contains(jsonString(board), "private quota") || !strings.Contains(jsonString(board), "quota limit") {
		t.Fatal(board)
	}
	waitEvolution(t, d, `(SELECT retry_at=0 FROM harness_evolution) AND EXISTS(SELECT 1 FROM harness_evolution_entries WHERE kind='analysis' AND content='Completed after reset')`)
	// The next outage provides no hint. Use the last successful reset for
	// this model, with no dedicated probe or extra model call.
	d.request("POST", "evolution", local, obj{"action": "create", "title": "New issue", "text": "Check the report"}, 200)
	waitEvolution(t, d, `EXISTS(SELECT 1 FROM harness_evolution_entries WHERE kind='error' AND content LIKE '%estimated wait%')`)
	waitEvolution(t, d, `(SELECT retry_at=0 FROM harness_evolution) AND (SELECT COUNT(*)=2 FROM harness_evolution_entries WHERE kind='analysis')`)
	if calls.Load() != 4 {
		t.Fatal(calls.Load())
	}
}

func TestEvolutionProactiveSwitch(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []model.Message }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("automatic review was not cancelled")
			}
			return
		}
		if !strings.Contains(messageText(req.Messages[1]), `"author":"You"`) {
			t.Error("automatic investigation restarted in passive mode")
		}
		call := model.Call{ID: "submit", Type: "function", Function: model.Function{Name: "submit_evolution", Arguments: `{"summary":"No issues"}`}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Calls: []model.Call{call}}}}})
	}))
	t.Cleanup(provider.Close)
	d := deviceTest{newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test"}, HTTP: provider.Client()}), t}
	local := d.browser("local")
	if _, err := d.db.Exec(`INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run)
	 VALUES('member','task','agent_primary','chat','USER','{"text":"Check the previous errors"}','DONE','Diagnosis complete','',1,'task')`); err != nil {
		t.Fatal(err)
	}
	d.request("POST", "evolution", local, obj{"action": "configure", "enabled": true, "proactive": true}, 200)
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("proactive review never started")
	}
	d.request("POST", "evolution", local, obj{"action": "configure", "enabled": true, "proactive": false}, 200)
	waitEvolution(t, d, `NOT EXISTS(SELECT 1 FROM harness_inbox WHERE source='EVOLUTION' AND status<>'DONE')`)
	var seen bool
	if err := d.db.QueryRow("SELECT EXISTS(SELECT 1 FROM harness_evolution_seen)").Scan(&seen); err != nil || seen {
		t.Fatal("cancelled review consumed an outcome", err)
	}
	// A manual review in passive mode can still examine that task.
	d.request("POST", "evolution", local, obj{"action": "review"}, 200)
	waitEvolution(t, d, `EXISTS(SELECT 1 FROM harness_evolution_seen WHERE root='task')`)
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}
