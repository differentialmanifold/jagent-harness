package harness

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// TestToolOutputWithoutSessionID documents the current, misleading behavior.
//
// A snapshot is stored under the session that owns it (outputDir hashes the
// owner and the session ID). When mainbot calls tool_output from its own
// conversation with only an outputId, readOutput falls back to the caller's
// session. The Project session's snapshot is never consulted, and the missing
// file is reported as "Output unavailable in this session", which reads as if
// the output itself were gone instead of saying that a sessionId is required to
// read another session's output.
//
// This is a characterization test: it passes on the unmodified code and is
// expected to be updated when the error is made explicit.
func TestToolOutputWithoutSessionID(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{db: db}
	const user = "user"

	// A Project session owns the oversized tool output.
	project, err := s.newProjectSession(ctx, user, "", sessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Mainbot reads it from its own conversation.
	var chat conversation
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		chat, err = newConversation(ctx, tx, user, mainbot, "Repair")
		return err
	}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("JAGENT_OUTPUT_DIR", t.TempDir())
	ref, err := writeOutput(user, project.ID, strings.NewReader("project tool output"), "")
	if err != nil {
		t.Fatal(err)
	}
	outputID, _ := ref["outputId"].(string)

	// The snapshot really is on disk, under the Project session's directory.
	snapshot := filepath.Join(outputDir(user, project.ID), outputID)
	if _, err = os.Stat(snapshot); err != nil {
		t.Fatalf("snapshot missing before tool_output: %v", err)
	}
	mainbotJob := job{Agent: mainbot, Request: submission{Session: chat.ID}}

	// Without a sessionId the lookup is scoped to mainbot's own conversation.
	_, err = s.serverTool(ctx, user, mainbotJob, call{Name: outputTool.Name, Arguments: obj{"outputId": outputID}})
	if err == nil {
		t.Fatal("expected an error when sessionId is omitted")
	}
	if err.Error() != "Output unavailable in this session" {
		t.Fatalf("unexpected error without sessionId: %q", err)
	}
	var p *problem
	if !errors.As(err, &p) || p.Status != 400 || p.Code != "INVALID_REQUEST" {
		t.Fatalf("expected INVALID_REQUEST, got %#v", err)
	}

	// Control: naming the Project session makes the same output readable.
	value, err := s.serverTool(ctx, user, mainbotJob, call{Name: outputTool.Name, Arguments: obj{"outputId": outputID, "sessionId": project.ID}})
	if err != nil {
		t.Fatalf("tool_output with sessionId: %v", err)
	}
	if got := value.(obj)["content"]; got != "project tool output" {
		t.Fatalf("unexpected content with sessionId: %v", got)
	}
}
