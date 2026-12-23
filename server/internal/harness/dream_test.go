package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/schedule"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func TestNightlyWikiLifecycle(t *testing.T) {
	const insights = "Verify a change against an independent observation."
	const fact = "The staging observatory uses an optical clock."
	const old = "Ran the calibration script on staging."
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
		var input struct {
			WikiEntries      []wiki.Entry
			PreviousInsights string
		}
		if err := json.Unmarshal([]byte(messageText(q.Messages[1])), &input); err != nil || input.PreviousInsights != old || len(input.WikiEntries) != 1 || !strings.Contains(input.WikiEntries[0].Content, fact) {
			t.Error("incorrect wiki scope")
			return
		}
		args := obj{"insights": []string{insights}, "entries": []obj{{"id": input.WikiEntries[0].ID, "reason": "Group by instrument", "topic": "Calibration", "keywords": []string{"stargazer", "optics"}}}}
		reply := model.Message{Role: "assistant", Calls: []model.Call{{ID: "dream", Type: "function", Function: model.Function{Name: dreamTool.Name, Arguments: jsonString(args)}}}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": reply}}})
	}))
	defer provider.Close()
	ctx := t.Context()
	f := newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test", Window: 128000, Attempts: 1}, HTTP: provider.Client()})
	const owner = "local"
	if err := f.s.ensurePrimaryAgent(ctx, owner); err != nil {
		t.Fatal(err)
	}
	edit := obj{"action": "memory.add", "category": "fact", "content": fact, "keywords": []string{"stargazer"}, "revision": 1, "reason": "Observed on site"}
	if code, body := f.bearer(t, "POST", "personal/agents/agent_primary/knowledge", jsonString(edit)); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	var err error
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		return wiki.Put(ctx, tx, "other", wiki.Entry{Agent: primaryAgentID, ID: "private", Path: "private.md", Content: "private details"})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE harness_dreams SET insights=$2 WHERE owner=$1", owner, old); err != nil {
		t.Fatal(err)
	}
	due := time.Now().Add(25 * time.Hour)
	if err := schedule.DispatchDue(ctx, f.db, due, true, f.s.dispatchSchedule); err != nil {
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
	chat, err := getConversation(ctx, f.db, owner, primaryAgentID, dream.Session)
	if err != nil || chat.InternalKind != "dream" {
		t.Fatal("missing dedicated dream chat", err)
	}
	if code, _ := f.bearer(t, "POST", "personal/agents/agent_primary/conversations/"+dream.Session, `{"text":"hello"}`); code != 400 {
		t.Fatalf("dream accepted a foreground message (%d)", code)
	}
	if code, body := f.bearer(t, "GET", "personal/agents/agent_primary/wiki?q=optics", ""); code != 200 || !strings.Contains(string(body), insights) || !strings.Contains(string(body), "Calibration") {
		t.Fatalf("wiki view: %d %s", code, body)
	}
	for _, agent := range []string{primaryAgentID, ""} {
		_, prompt, _, err := f.s.projectPrompt(ctx, owner, job{Agent: agent})
		if err != nil || strings.Contains(prompt, fact) || strings.Contains(prompt, old) || !strings.Contains(prompt, insights) {
			t.Fatalf("incorrect system prompt for %q: %v", agent, err)
		}
	}
	project, err := f.s.newProjectSession(ctx, owner, primaryAgentID, sessionOptions{Title: "Calibration"})
	if err != nil {
		t.Fatal(err)
	}
	j := job{Request: submission{Session: project.ID, Run: "run_calibrate"}}
	first := recordTestInput(t, f.s, owner, j, input{Role: "user", Content: "stargazer"})
	if !strings.Contains(messageText(first[0]), insights) || !strings.Contains(jsonString(first[1:]), fact) {
		t.Fatal("missing project context")
	}
	steered := recordTestInput(t, f.s, owner, j, input{Role: "user", Content: "Where is Jupiter?"})
	if len(steered) != len(first)+1 || jsonString(steered[:len(first)]) != jsonString(first) {
		t.Fatal("unrelated steering should append only the new question")
	}
	if shared, err := injected(ctx, f.db, "other"); err != nil || shared != "" {
		t.Fatal("cross-owner insights", err)
	}
	if _, err := f.s.editKnowledge(ctx, owner, primaryAgentID, "", "memory.add", "USER", obj{"content": "new note", "category": "fact", "reason": "new information", "revision": 3}); err != nil {
		t.Fatal(err)
	}
	if err := schedule.DispatchDue(ctx, f.db, due, true, f.s.dispatchSchedule); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.db.QueryRow("SELECT count(*) FROM harness_inbox WHERE source=$1", dreamSource).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate nightly receipt %d %v", count, err)
	}
}

func TestDreamValidation(t *testing.T) {
	docs := []wiki.Entry{{ID: "known"}}
	for _, arguments := range []string{
		`{}`, `{"insights":null}`, `{"insights":"test"}`, `{"insights":[{}]}`,
		`{"insights":[],"entries":[{"id":"other","reason":"test"}]}`,
		`{"insights":[],"extra":true}`,
		jsonString(obj{"insights": []string{strings.Repeat("字", insightLimit-1), "a"}}),
	} {
		msg := model.Message{Calls: []model.Call{{Function: model.Function{Name: dreamTool.Name, Arguments: arguments}}}}
		if _, err := parseDream(msg, docs); err == nil {
			t.Errorf("accepted invalid dream %s", arguments)
		}
	}
}

func TestDreamUsesSelectedInsights(t *testing.T) {
	const rule = "Check for a completed action before retrying after a timeout."
	const preference = "The user prefers concise explanations in Chinese."
	atLimit := strings.Repeat("字", insightLimit)
	for _, tc := range []struct {
		submitted []string
		want      string
	}{
		{[]string{}, ""},
		{[]string{preference}, preference},
		{[]string{" " + rule, "", preference, rule, "two\nlines"}, rule + "\n" + preference},
		{[]string{atLimit}, atLimit},
	} {
		msg := model.Message{Calls: []model.Call{{Function: model.Function{Name: dreamTool.Name, Arguments: jsonString(obj{"insights": tc.submitted})}}}}
		result, err := parseDream(msg, nil)
		if err != nil || result.Insights != tc.want {
			t.Errorf("injected memory = %q, want %q, err %v", result.Insights, tc.want, err)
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
		reply := model.Message{Role: "assistant", Calls: []model.Call{{ID: "dream", Type: "function", Function: model.Function{Name: dreamTool.Name, Arguments: jsonString(obj{"insights": []string{insights}})}}}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": reply}}})
	}))
	client := model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test", Window: 1800, Attempts: 1}, HTTP: provider.Client()}
	doc := wiki.Entry{ID: "long", Agent: primaryAgentID, Content: strings.Repeat("核对。", 2500) + marker}
	batch, result, err := synthesize(t.Context(), client, "", []wiki.Entry{doc}, "Curate")
	provider.Close()
	if err != nil || requests < 2 || text.String() != doc.Content || len(batch) != 1 || result.Insights != "Final guidance" {
		t.Fatalf("incomplete synthesis (%d requests, %v)", requests, err)
	}
}

func TestDreamConsolidationWithConcurrentEditor(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		t.Run(map[bool]string{false: "consolidate", true: "stale evidence"}[concurrent], func(t *testing.T) {
			const owner = "local"
			const principle = "Check each assumption against current evidence."
			input := make(chan []wiki.Entry, 1)
			answer := make(chan struct{})
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q struct{ Messages []model.Message }
				var payload struct{ WikiEntries []wiki.Entry }
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil || len(q.Messages) != 2 {
					t.Error("invalid model request")
					return
				}
				if err := json.Unmarshal([]byte(messageText(q.Messages[1])), &payload); err != nil {
					t.Error(err)
					return
				}
				select {
				case input <- payload.WikiEntries:
				case <-r.Context().Done():
					return
				}
				select {
				case <-answer:
				case <-r.Context().Done():
					return
				}
				changes := []obj{{"id": "old", "reason": "The latest observation corrects the calibration.", "content": "The optic needs blue calibration.", "wikiPath": "Atlas/calibration.md"}, {"id": "new", "reason": "The corrected file includes the new observation.", "remove": true}}
				msg := model.Message{Role: "assistant", Calls: []model.Call{{ID: "tool", Type: "function", Function: model.Function{Name: dreamTool.Name, Arguments: jsonString(obj{"insights": []string{principle}, "entries": changes})}}}}
				json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": msg}}})
			}))
			defer provider.Close()
			f := newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "curator", Window: 128000, Attempts: 1}, HTTP: provider.Client()})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := f.s.ensurePrimaryAgent(ctx, owner); err != nil {
				t.Fatal(err)
			}
			var dream receipt
			err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
				for _, file := range []wiki.Entry{{ID: "old", Path: "Notes/optics.md", Content: "The optic needs red calibration.", ReviewedAt: 3, Version: 1}, {ID: "new", Path: "Atlas/calibration.md", Content: "Recheck confirms blue calibration for the optic.", Version: 4}} {
					file.Agent = primaryAgentID
					if err := wiki.Put(ctx, tx, owner, file); err != nil {
						return err
					}
				}
				id, err := f.s.dispatchSchedule(ctx, tx, schedule.Execution{Owner: owner, Agent: primaryAgentID, Task: schedule.Task{Spec: schedule.Spec{Title: "Curate", Prompt: "Review updates"}, Builtin: true}})
				if err != nil {
					return err
				}
				dream, err = getReceipt(ctx, tx, owner, id)
				if err != nil {
					return err
				}
				return f.s.claimDecision(ctx, tx, owner, dream)
			})
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { _, err := f.s.dream(ctx, owner, dream); done <- err }()
			select {
			case batch := <-input:
				if len(batch) != 2 || batch[0].ID != "new" || batch[1].ID != "old" {
					t.Fatalf("expected new file then related old file, got %+v", batch)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if concurrent {
				_, err = f.s.editKnowledge(ctx, owner, primaryAgentID, "", "memory.edit", "USER", obj{"id": "old", "oldText": "red", "content": "green", "revision": 1, "version": 1, "reason": "New measurement"})
				if err != nil {
					t.Fatal(err)
				}
			}
			close(answer)
			err = <-done
			old, readErr := wiki.Get(ctx, f.db, owner, "old")
			if readErr != nil {
				t.Fatal(readErr)
			}
			_, newErr := wiki.Get(ctx, f.db, owner, "new")
			insights, readErr := injected(ctx, f.db, owner)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if concurrent {
				if err == nil || newErr != nil || !strings.Contains(old.Content, "green") || insights != "" {
					t.Fatalf("stale publication: %+v %v %q %v", old, newErr, insights, err)
				}
				return
			}
			if err != nil || !errors.Is(newErr, sql.ErrNoRows) || old.Path != "Atlas/calibration.md" || old.Content != "The optic needs blue calibration." || insights != principle {
				t.Fatalf("consolidation: %+v %v %q %v", old, newErr, insights, err)
			}
			var audits int
			if err = f.db.QueryRow("SELECT count(*) FROM harness_changes WHERE owner=$1", owner).Scan(&audits); err != nil || audits != 2 {
				t.Fatalf("audit entries %d: %v", audits, err)
			}
		})
	}
}

func TestDreamBatchPairsNewFilesAndSkipsCompletedWork(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		for _, doc := range []wiki.Entry{
			{ID: "new1", Path: "A/a.md", Version: 2, Content: "telescope"},
			{ID: "new2", Path: "B/b.md", Version: 3, Content: "jetty"},
			{ID: "old", Path: "C/c.md", Version: 1, ReviewedAt: 5, Content: "jetty"},
			{ID: "done", Path: "A/d.md", Version: 1, ReviewedAt: 10, Content: "telescope"},
			{ID: "later", Path: "A/e.md", Version: 11, Content: "telescope"},
		} {
			if err := wiki.Put(ctx, tx, "local", doc); err != nil {
				return err
			}
		}
		for _, id := range []string{"x", "y", "z", "w"} {
			if err := wiki.Put(ctx, tx, "local", wiki.Entry{ID: id, Path: id + ".md", Content: "other", Version: 1, ReviewedAt: 4}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	batch, err := dreamBatch(ctx, f.db, "local", 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range batch {
		ids = append(ids, e.ID)
	}
	if len(ids) < 3 || ids[0] != "new1" || ids[1] != "new2" || ids[2] != "old" || slices.Contains(ids, "done") || slices.Contains(ids, "later") {
		t.Fatalf("unexpected batch %v", ids)
	}
}
