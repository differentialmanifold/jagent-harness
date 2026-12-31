package harness

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

const (
	reviewOwner   = "review-owner"
	reviewAgent   = "review-agent"
	reviewSession = "review-session"
	reviewMessage = "review-message"
	reviewSkill   = "skills/review-skill/SKILL.md"
)

func reviewReply(op obj) string {
	op["futureUse"] = "During deployments, check the active environment to avoid changing the wrong one."
	return jsonString(op)
}

type reviewFixture struct {
	db     *sql.DB
	server *Server
}

func newReviewFixture(t *testing.T, memory, skill, reply string) *reviewFixture {
	t.Helper()
	db, err := store.Open(t.Context(), "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	profile := agentProfile{ID: reviewAgent, Name: "Review Agent", Revision: 3, Enabled: true, Disabled: []string{}}
	if _, err = db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES($1,$2,$3,$4,true)", reviewOwner, reviewAgent, profile.Revision, jsonString(profile)); err != nil {
		t.Fatal(err)
	}
	if err = store.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		for i, part := range strings.Split(memory, "\n\n") {
			if part != "" {
				id := fmt.Sprint(i)
				if err := wiki.Put(t.Context(), tx, reviewOwner, wiki.Entry{Agent: reviewAgent, ID: id, Path: "Notes/" + id + ".md", Content: part, Version: int64(i + 1)}); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	body := jsonString(model.Message{Role: "user", Content: "Deploy notes."})
	if _, err = db.Exec("INSERT INTO harness_messages(owner,session,seq,id,run,body,created_at) VALUES($1,$2,1,$3,'run_1',$4,0)", reviewOwner, reviewSession, reviewMessage, body); err != nil {
		t.Fatal(err)
	}
	if skill != "" {
		if _, err = db.Exec("INSERT INTO harness_knowledge(owner,scope,path,content,media,created,updated) VALUES($1,$2,$3,$4,'text/markdown',0,0)", reviewOwner, "agent/"+reviewAgent, reviewSkill, skill); err != nil {
			t.Fatal(err)
		}
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Calls: []model.Call{{ID: "review", Type: "function", Function: model.Function{Name: "submit_review", Arguments: reply}}}}}}})
	}))
	t.Cleanup(provider.Close)
	server := &Server{db: db, worker: testWorker(t, db), model: model.Client{Config: model.Config{BaseURL: provider.URL, Model: "fixture", Window: 128000, Attempts: 1}, HTTP: provider.Client()}}
	return &reviewFixture{db: db, server: server}
}

func (f *reviewFixture) evidence(messages ...obj) string {
	return jsonString(reviewEvidence{Revision: 3, Messages: messages})
}

func (f *reviewFixture) defaultEvidence() string {
	return f.evidence(obj{"messageId": reviewMessage, "sessionId": reviewSession, "role": "tool", "skillPath": reviewSkill, "content": "# Review skill\nold line\n"})
}

func (f *reviewFixture) review(t *testing.T, text string) (string, error) {
	t.Helper()
	ctx := t.Context()
	var evidence reviewEvidence
	if err := json.Unmarshal([]byte(text), &evidence); err != nil {
		t.Fatal(err)
	}
	if err := f.server.ensurePrimaryAgent(ctx, reviewOwner); err != nil {
		t.Fatal(err)
	}
	err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		chat, err := newConversation(ctx, tx, reviewOwner, reviewAgent, "Source")
		if err != nil {
			return err
		}
		return createReviewChat(ctx, tx, reviewOwner, reviewAgent, chat.ID, receipt{ID: "review_1", Agent: primaryAgentID, Source: reviewSource, Sender: "AFTER_WORK", Review: &evidence})
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := getReceipt(ctx, f.db, reviewOwner, "review_1")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error { return f.server.claimDecision(ctx, tx, reviewOwner, r) }); err != nil {
		t.Fatal(err)
	}
	return f.server.review(ctx, reviewOwner, r)
}

func TestReviewChatIdentifiesReviewedAgent(t *testing.T) {
	f := newReviewFixture(t, "", "", jsonString(obj{"action": "none"}))
	if _, err := f.review(t, f.defaultEvidence()); err != nil {
		t.Fatal(err)
	}
	r, err := getReceipt(t.Context(), f.db, reviewOwner, "review_1")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := getConversation(t.Context(), f.db, reviewOwner, primaryAgentID, r.Session)
	if err != nil || chat.InternalKind != "review" || chat.ReviewedAgent != reviewAgent {
		t.Fatalf("review chat %+v: %v", chat, err)
	}
}

func (f *reviewFixture) profile(t *testing.T) struct {
	agentProfile
	Memory string
} {
	t.Helper()
	p, err := getProfile(t.Context(), f.db, reviewOwner, reviewAgent)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := wiki.List(t.Context(), f.db, reviewOwner)
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, d := range docs {
		parts = append(parts, d.Content)
	}
	return struct {
		agentProfile
		Memory string
	}{p, strings.Join(parts, "\n\n")}
}

func (f *reviewFixture) changes(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM harness_changes WHERE owner=$1", reviewOwner).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *reviewFixture) skill(t *testing.T, path string) string {
	t.Helper()
	var content string
	if err := f.db.QueryRow("SELECT content FROM harness_knowledge WHERE owner=$1 AND scope=$2 AND path=$3", reviewOwner, "agent/"+reviewAgent, path).Scan(&content); err != nil {
		if err == sql.ErrNoRows {
			return ""
		}
		t.Fatal(err)
	}
	return content
}

func TestReviewAction(t *testing.T) {
	cases := []struct {
		name string
		op   obj
		want string
		err  string
	}{
		{"memory.add", obj{"action": "memory.add"}, "memory.add", ""},
		{"obsolete memory.patch", obj{"action": "memory.patch", "content": "replacement"}, "", "Unsupported review operation"},
		{"memory.edit with content", obj{"action": "memory.edit", "content": "replacement"}, "memory.edit", ""},
		{"memory.edit with empty content", obj{"action": "memory.edit", "content": ""}, "memory.remove", ""},
		{"memory.edit with whitespace content", obj{"action": "memory.edit", "content": "  \t "}, "memory.edit", ""},
		{"memory.remove", obj{"action": "memory.remove"}, "memory.remove", ""},
		{"skills.save", obj{"action": "skills.save"}, "skills.save", ""},
		{"skills.patch", obj{"action": "skills.patch", "content": "replacement"}, "skills.patch", ""},
		{"skills.remove", obj{"action": "skills.remove", "path": reviewSkill}, "", "Review cannot remove skills"},
		{"internal memory.restore", obj{"action": "memory.restore"}, "", "Unsupported review operation"},
		{"unknown memory action", obj{"action": "memory.unknown"}, "", "Unsupported review operation"},
		{"missing action", obj{"path": reviewSkill}, "", "Unsupported review operation"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, err := reviewAction(tc.op)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if action != tc.want {
				t.Fatalf("action = %q, want %q", action, tc.want)
			}
		})
	}
}

func TestReviewAcceptsSupportedOperations(t *testing.T) {
	baseMemory := "Keep this.\n\n[fact] old span"
	baseSkill := "# Review skill\nold line\n"
	cases := []struct {
		name         string
		memory       string
		skill        string
		op           obj
		wantMemory   string
		wantSkill    string
		wantSkillNew string
	}{
		{
			name:       "memory.add",
			memory:     "Keep this.",
			op:         obj{"action": "memory.add", "category": "fact", "content": "added fact", "reason": "Supported by evidence", "evidenceRef": 1},
			wantMemory: "Keep this.\n\nadded fact",
		},
		{
			name:       "memory.edit",
			memory:     baseMemory,
			op:         obj{"action": "memory.edit", "oldText": "old span", "content": "new span", "reason": "Supported by evidence", "evidenceRef": 1},
			wantMemory: "Keep this.\n\n[fact] new span",
		},
		{
			name:       "memory.remove",
			memory:     baseMemory,
			op:         obj{"action": "memory.remove", "oldText": "old span", "reason": "Supported by evidence", "evidenceRef": 1},
			wantMemory: "Keep this.\n\n[fact]",
		},
		{
			name:         "skills.save",
			op:           obj{"action": "skills.save", "path": "skills/new-skill/SKILL.md", "content": "# New skill\n", "reason": "Supported by evidence", "evidenceRef": 1},
			wantSkillNew: "skills/new-skill/SKILL.md",
			wantSkill:    "# New skill\n",
		},
		{
			name:      "skills.patch",
			skill:     baseSkill,
			op:        obj{"action": "skills.patch", "path": reviewSkill, "oldText": "old line", "content": "new line", "reason": "Supported by evidence", "evidenceRef": 1},
			wantSkill: "# Review skill\nnew line\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newReviewFixture(t, tc.memory, tc.skill, reviewReply(tc.op))
			answer, err := f.review(t, f.defaultEvidence())
			if err != nil {
				t.Fatalf("review returned error: %v", err)
			}
			if answer != "Saved: Supported by evidence" {
				t.Fatalf("answer = %q", answer)
			}
			p := f.profile(t)
			if p.Revision != 4 {
				t.Errorf("revision = %d, want 4", p.Revision)
			}
			if p.Memory != tc.wantMemory {
				t.Errorf("memory = %q, want %q", p.Memory, tc.wantMemory)
			}
			path := reviewSkill
			if tc.wantSkillNew != "" {
				path = tc.wantSkillNew
			}
			if tc.wantSkill != "" {
				if got := f.skill(t, path); got != tc.wantSkill {
					t.Errorf("skill %s = %q, want %q", path, got, tc.wantSkill)
				}
			}
			if n := f.changes(t); n != 1 {
				t.Errorf("changes = %d, want 1", n)
			}
		})
	}
}

func TestReviewMemoryEditReplacement(t *testing.T) {
	for _, content := range []string{"", "   "} {
		f := newReviewFixture(t, "left(old)right", "", reviewReply(obj{"action": "memory.edit", "oldText": "(old)", "content": content, "reason": "r", "evidenceRef": 1}))
		if _, err := f.review(t, f.defaultEvidence()); err != nil {
			t.Fatal(err)
		}
		if got := f.profile(t).Memory; got != "left"+content+"right" {
			t.Fatalf("unexpected memory after replacement %q: %q", content, got)
		}
	}
}

func TestReviewRejectsUnsupportedOperations(t *testing.T) {
	baseMemory := "Keep this.\n\n[fact] old span"
	cases := []struct {
		name string
		op   obj
		want string
	}{
		{"missing replacement", obj{"action": "memory.edit", "oldText": "old span", "reason": "r", "evidenceRef": 1}, "replacement content"},
		{"null replacement", obj{"action": "memory.edit", "content": nil, "oldText": "old span", "reason": "r", "evidenceRef": 1}, "replacement content"},
		{"non-string replacement", obj{"action": "skills.patch", "content": false, "path": reviewSkill, "oldText": "old line", "reason": "r", "evidenceRef": 1}, "replacement content"},
		{"internal memory.restore", obj{"action": "memory.restore", "oldText": "old span", "content": "restored", "reason": "r", "evidenceRef": 1}, "Unsupported review operation"},
		{"unknown memory action", obj{"action": "memory.unknown", "oldText": "old span", "content": "x", "reason": "r", "evidenceRef": 1}, "Unsupported review operation"},
		{"skills.remove", obj{"action": "skills.remove", "path": reviewSkill, "oldText": "old line", "reason": "r", "evidenceRef": 1}, "Review cannot remove skills"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newReviewFixture(t, baseMemory, "# Review skill\nold line\n", reviewReply(tc.op))
			_, err := f.review(t, f.defaultEvidence())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if p := f.profile(t); p.Revision != 3 || p.Memory != baseMemory {
				t.Fatalf("profile changed: revision %d memory %q", p.Revision, p.Memory)
			}
			if n := f.changes(t); n != 0 {
				t.Fatalf("changes = %d, want 0", n)
			}
		})
	}
}

func TestReviewSkipsEditsWithoutFutureUse(t *testing.T) {
	for _, op := range []obj{
		{"action": "memory.add", "category": "fact", "content": "The directory was listed."},
		{"action": "skills.save", "path": "skills/list/SKILL.md", "content": "Run ls.", "futureUse": "  "},
	} {
		op["evidenceRef"], op["reason"] = 1, "The command succeeded."
		f := newReviewFixture(t, "Keep this.", "", jsonString(op))
		answer, err := f.review(t, f.evidence(obj{"messageId": reviewMessage, "sessionId": reviewSession, "role": "tool", "status": "SUCCEEDED", "content": "file.txt"}))
		if err != nil || answer != "No durable change needed." || f.changes(t) != 0 || f.profile(t).Revision != 3 {
			t.Errorf("routine %v: %q, %v", op["action"], answer, err)
		}
	}
}

func TestReviewRequiresEvidence(t *testing.T) {
	baseMemory := "Keep this.\n\n[fact] old span"
	cases := []struct {
		name string
		op   obj
	}{
		{"missing citation", obj{"action": "memory.add", "category": "fact", "content": "added fact", "reason": "r"}},
		{"unknown message", obj{"action": "memory.add", "category": "fact", "content": "added fact", "reason": "r", "evidenceRef": 2}},
		{"unknown session", obj{"action": "memory.add", "category": "fact", "content": "added fact", "reason": "r", "evidenceRef": -1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newReviewFixture(t, baseMemory, "", reviewReply(tc.op))
			_, err := f.review(t, f.defaultEvidence())
			if err == nil || !strings.Contains(err.Error(), "Review must cite its evidence") {
				t.Fatalf("error = %v, want evidence error", err)
			}
			if p := f.profile(t); p.Revision != 3 || p.Memory != baseMemory {
				t.Fatalf("profile changed: revision %d memory %q", p.Revision, p.Memory)
			}
			if n := f.changes(t); n != 0 {
				t.Fatalf("changes = %d, want 0", n)
			}
		})
	}
}

func TestReviewInspectsOnlyAssignedResults(t *testing.T) {
	f := newReviewFixture(t, "", "", "")
	ctx := t.Context()
	j := job{Request: submission{Run: "run_1", Session: reviewSession}}
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		return record(ctx, tx, reviewOwner, j, "tool", model.Message{Role: "tool", Content: strings.Repeat("test", 1000), Reasoning: "hidden"}, obj{"messageId": "result", "status": "SUCCEEDED"})
	}); err != nil {
		t.Fatal(err)
	}
	e := &reviewEvidence{Messages: []obj{
		{"role": "user", "messageId": reviewMessage, "sessionId": reviewSession},
		{"role": "tool", "messageId": "result", "sessionId": reviewSession},
	}}
	inspect := func(owner, refs string) ([]obj, error) {
		return f.server.inspectReview(ctx, owner, e, model.Call{Function: model.Function{Arguments: `{"evidenceRefs":` + refs + `}`}})
	}
	for _, refs := range []string{"[]", "[1]", "[0]", "[3]", "[2.5]"} {
		if _, err := inspect(reviewOwner, refs); err == nil {
			t.Fatal("invalid review references accepted", refs)
		}
	}
	if _, err := inspect("unrelated", "[2]"); err != sql.ErrNoRows {
		t.Fatal("cross-account inspection", err)
	}
	reply := model.Message{Calls: []model.Call{{Function: model.Function{Name: "submit_review", Arguments: reviewReply(obj{"action": "memory.add", "evidenceRef": 2})}}}}
	if _, err := reviewOperation(reply, e); err == nil {
		t.Fatal("accepted an unseen tool result as evidence")
	}
	details, err := inspect(reviewOwner, "[2]")
	if err != nil || len(details) != 1 || details[0]["truncated"] != true || details[0]["content"] != strings.Repeat("test", 625) || strings.Contains(jsonString(details), "hidden") {
		t.Fatal("unexpected inspection result", err)
	}
	if op, err := reviewOperation(reply, e); err != nil || op["messageId"] != "result" {
		t.Fatal("inspected evidence missing from citation", op, err)
	}
}

func TestReviewRequiresStoredEvidence(t *testing.T) {
	f := newReviewFixture(t, "Keep this.", "", reviewReply(obj{"action": "memory.add", "category": "fact", "content": "added fact", "reason": "r", "evidenceRef": 1}))
	text := f.evidence(obj{"messageId": "missing-message", "sessionId": reviewSession, "role": "user", "content": "Deploy notes."})
	_, err := f.review(t, text)
	if err == nil || !strings.Contains(err.Error(), "Evidence must belong to this conversation") {
		t.Fatalf("error = %v, want stored evidence error", err)
	}
	if p := f.profile(t); p.Memory != "Keep this." {
		t.Fatalf("memory = %q, want %q", p.Memory, "Keep this.")
	}
}

func TestReviewSkipsStaleRevision(t *testing.T) {
	f := newReviewFixture(t, "Keep this.", "", reviewReply(obj{"action": "memory.add", "category": "fact", "content": "added fact", "reason": "r", "evidenceRef": 1}))
	answer, err := f.review(t, jsonString(reviewEvidence{Revision: 2, Messages: []obj{{"messageId": reviewMessage, "sessionId": reviewSession, "role": "user", "content": "Deploy notes."}}}))
	if err != nil {
		t.Fatalf("stale review returned error: %v", err)
	}
	if answer != "Knowledge changed after this checkpoint; skipped stale evidence." {
		t.Fatalf("answer = %q", answer)
	}
	if p := f.profile(t); p.Revision != 3 || p.Memory != "Keep this." {
		t.Fatalf("profile changed: revision %d memory %q", p.Revision, p.Memory)
	}
}

func TestReviewEnforcesSkillPaths(t *testing.T) {
	longSkill := strings.Repeat("x", 15000)
	cases := []struct {
		name   string
		skill  string
		action string
		path   string
	}{
		{"patch unreadable skill", longSkill, "skills.patch", reviewSkill},
		{"save existing skill", "# Review skill\n", "skills.save", reviewSkill},
		{"save existing normalized path", "# Review skill\n", "skills.save", "./" + reviewSkill},
		{"save non manifest path", "", "skills.save", "skills/review-skill/notes.md"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newReviewFixture(t, "Keep this.", tc.skill, reviewReply(obj{"action": tc.action, "path": tc.path, "oldText": "unseen skill span", "content": "new", "reason": "r", "evidenceRef": 1}))
			_, err := f.review(t, f.defaultEvidence())
			if err == nil || !strings.Contains(err.Error(), "Review may only patch a previously read skill or create a new manifest") {
				t.Fatalf("error = %v, want path error", err)
			}
			if n := f.changes(t); n != 0 {
				t.Fatalf("changes = %d, want 0", n)
			}
		})
	}
}

func TestReviewerWikiKeywordsAndUndo(t *testing.T) {
	f := newReviewFixture(t, "Old project context.", "", reviewReply(obj{"action": "memory.add", "category": "lesson", "content": "The telemetry gateway shares staging and production credentials. Verify the active environment before deploying.", "keywords": []string{"telemetry"}, "reason": "Verified during deployment", "evidenceRef": 1}))
	if _, err := f.review(t, f.defaultEvidence()); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	search := func(want int) {
		t.Helper()
		entries, err := wiki.Search(ctx, f.db, reviewOwner, "telemetry", 0, 5)
		if err != nil || len(entries) != want {
			t.Fatalf("keyword search: %v %v", entries, err)
		}
	}
	search(1)
	var change string
	if err := f.db.QueryRow("SELECT id FROM harness_changes WHERE owner=$1", reviewOwner).Scan(&change); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.undoChange(ctx, reviewOwner, reviewAgent, change, obj{"revision": 4}); err != nil {
		t.Fatal(err)
	}
	search(0)
	if got := f.profile(t).Memory; got != "Old project context." {
		t.Fatalf("undo affected migrated entry: %q", got)
	}
}
