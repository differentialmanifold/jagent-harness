package harness

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInterruptedToolBatch(t *testing.T) {
	recent := []contextMessage{
		{message: model.Message{Role: "assistant", Calls: []model.Call{{ID: "lost"}, {ID: "saved"}}}},
		{message: model.Message{Role: "tool", CallID: "saved", Content: "done"}},
		{message: model.Message{Role: "user", Content: "Continue"}},
	}
	for _, n := range []int{2, 3} {
		got := contextMessages("", "", recent[:n], false)
		if len(got) != n+2 || got[2].CallID != "saved" || got[2].Content != "done" || got[3].Role != "tool" ||
			got[3].CallID != "lost" || !strings.Contains(messageText(got[3]), "unknown") {
			t.Fatal(got)
		}
	}
	if recent[0].message.Calls[1].ID != "saved" {
		t.Fatal("history changed")
	}
}

func TestCompactionPreservesHistoryAndResumesAtCursor(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Content: "The previous task used a local file."}}}})
	}))
	defer provider.Close()
	s := &Server{ctx: ctx, db: db, compaction: contextPolicy{true, .8, 2, 100}}
	client := model.Client{Config: model.Config{Model: "fixture", BaseURL: provider.URL, Window: 1800, Attempts: 1}, HTTP: &http.Client{Timeout: 3 * time.Second}}
	owner := "u"
	j := job{Request: submission{Session: "s", Run: "r"}}
	if _, err = db.Exec("INSERT INTO harness_sessions(owner,id,project,title,created_at,updated_at) VALUES('u','s','p','test',0,0)"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
			return record(ctx, tx, owner, j, "t", model.Message{Role: "user", Content: strings.Repeat("abcdef ", 100)}, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}
	ms, err := s.preparedContext(ctx, owner, j, "t", "System", nil, client)
	if err != nil || len(ms) != 3 || !strings.Contains(messageText(ms[0]), "previous task") {
		t.Fatalf("compacted context: %d %v", len(ms), err)
	}
	var stored, seq int
	db.QueryRow("SELECT COUNT(*) FROM harness_messages").Scan(&stored)
	db.QueryRow("SELECT seq FROM harness_compactions").Scan(&seq)
	if stored != 7 || seq != 5 {
		t.Fatalf("retained %d messages, cursor %d", stored, seq)
	}
	ms, err = s.preparedContext(ctx, owner, j, "t", "System", nil, client)
	if err != nil || len(ms) != 3 {
		t.Fatalf("resume: %d %v", len(ms), err)
	}
}

// Visible assistant text can stay tiny while the request accumulates reasoning.
// Compaction and the outbound guard must account for the same serialized input.
func TestCompactionCountsReasoningBeforePreflight(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "ctx.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO harness_sessions(owner,id,project,title,created_at,updated_at) VALUES('u','s','p','test',0,0)"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Content: "Earlier checks passed."}}}})
	}))
	defer provider.Close()
	client := model.Client{Config: model.Config{Model: "fixture", BaseURL: provider.URL, Window: 128000}, HTTP: provider.Client()}
	s := &Server{ctx: ctx, db: db, compaction: contextPolicy{true, .8, 20, 4000}}
	j := job{Request: submission{Session: "s", Run: "r"}}
	m := model.Message{Role: "assistant", Content: "Checked.", Reasoning: strings.Repeat("reasoning ", 1600)}
	if err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
		for range 24 {
			if err := record(ctx, tx, "u", j, "t", m, nil); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ms, err := s.preparedContext(ctx, "u", j, "t", "System", nil, client)
	if err != nil || len(ms) != 21 || calls != 1 {
		t.Fatalf("compaction: %d messages, %d summaries, %v", len(ms), calls, err)
	}
	if err := client.Config.CheckBudget(ms, nil); err != nil {
		t.Fatal(err)
	}
}

// The finished status the Console renders comes from compaction_end. Without token counts
// in that payload the UI can only show "Context compacted (? -> ? estimated tokens)".
func TestCompactionEndReportsEstimatedTokenCounts(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Content: "Earlier work finished."}}}})
	}))
	defer provider.Close()
	s := &Server{ctx: ctx, db: db, compaction: contextPolicy{true, .8, 2, 100}}
	client := model.Client{Config: model.Config{Model: "fixture", BaseURL: provider.URL, Window: 1800, Attempts: 1}, HTTP: &http.Client{Timeout: 3 * time.Second}}
	j := job{Request: submission{Session: "s", Run: "r"}}
	if _, err = db.Exec("INSERT INTO harness_sessions(owner,id,project,title,created_at,updated_at) VALUES('u','s','p','test',0,0)"); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		if err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
			return record(ctx, tx, "u", j, "t", model.Message{Role: "user", Content: strings.Repeat("abcdef ", 100)}, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}
	tools := []model.Tool{{Name: "read", Parameters: obj{"type": "object"}}}
	ms, err := s.preparedContext(ctx, "u", j, "t", "System", tools, client)
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := s.events(ctx, "u", "s", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var start, end obj
	for _, event := range events {
		switch event.Type {
		case "compaction_start":
			start = event.Payload
		case "compaction_end":
			end = event.Payload
		}
	}
	before, beforeOK := end["estimatedTokensBefore"].(float64)
	after, afterOK := end["estimatedTokensAfter"].(float64)
	if !beforeOK || !afterOK {
		t.Fatalf("compaction_end payload lacks token counts: %v", end)
	}
	startTokens, _ := start["estimatedTokens"].(float64)
	if int(before) != int(startTokens) || int(after) != model.EstimatedInputTokens(ms, tools) {
		t.Fatalf("compaction_end counts = %d -> %d, want %d -> %d", int(before), int(after), int(startTokens), model.EstimatedInputTokens(ms, tools))
	}
	if before <= after {
		t.Fatalf("compaction did not reduce the estimate: %d -> %d", int(before), int(after))
	}
}

func TestSkillArchiveLayouts(t *testing.T) {
	cases := []struct {
		files map[string]string
		want  string
		bad   bool
	}{
		{map[string]string{"SKILL.md": "---\nname: My method\n---\n", "refs/a.txt": "a"}, "skills/my-method/refs/a.txt", false},
		{map[string]string{"bundle/one/SKILL.md": "one", "bundle/one/example.txt": "example", "README": "outside"}, "skills/one/example.txt", false},
		{map[string]string{"SKILL.md": "x", "../outside": "oops"}, "", true},
		{map[string]string{"a/SKILL.md": "a", "another/a/SKILL.md": "b"}, "", true},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for path, data := range tc.files {
			w, err := zw.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(data))
		}
		zw.Close()
		zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		files, err := archiveFiles(zr, "bundle.zip")
		if (err != nil) != tc.bad {
			t.Fatalf("unexpected archive result %v", err)
		}
		if tc.want != "" && files[tc.want] == "" {
			t.Fatalf("missing resource %s", tc.want)
		}
	}
}
func TestImageValidation(t *testing.T) {
	if validateImages([]imageRef{{URL: "data:image/png;base64,bm90LWFuLWltYWdl"}}) == nil {
		t.Fatal("mislabeled image accepted")
	}
	imgs := []imageRef{{URL: "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=="}}
	if err := validateImages(imgs); err != nil || imgs[0].Name != "image-1.gif" || imgs[0].Type != "image/gif" {
		t.Fatalf("image normalization: %v", err)
	}
}
