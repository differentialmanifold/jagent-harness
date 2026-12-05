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

type outputFixture struct {
	s        *Server
	user     string
	project  session
	chat     conversation
	outputID string
}

// newOutputFixture creates a Project session that owns a snapshot, plus a
// separate mainbot conversation that can read it by sessionId.
func newOutputFixture(t *testing.T) outputFixture {
	t.Helper()
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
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
	return outputFixture{s: s, user: user, project: project, chat: chat, outputID: outputID}
}

// TestToolOutputWithoutSessionID is a regression test for the misleading
// session-scope error. A snapshot stored for a Project session must not be
// reported as if the output itself were missing when mainbot reads it from its
// own conversation without a sessionId.
func TestToolOutputWithoutSessionID(t *testing.T) {
	f := newOutputFixture(t)
	mainbotJob := job{Agent: mainbot, Request: submission{Session: f.chat.ID}}

	_, err := f.s.serverTool(t.Context(), f.user, mainbotJob, call{Name: outputTool.Name, Arguments: obj{"outputId": f.outputID}})
	if err == nil {
		t.Fatal("expected an error when sessionId is omitted")
	}
	const want = "Output not found in the current session; pass sessionId to read an output snapshot from another session"
	if err.Error() != want {
		t.Fatalf("unexpected error without sessionId: %q", err)
	}
	if strings.Contains(err.Error(), "Output unavailable in this session") {
		t.Fatalf("old misleading error leaked: %q", err)
	}
	var p *problem
	if !errors.As(err, &p) || p.Status != 400 || p.Code != "INVALID_REQUEST" {
		t.Fatalf("expected INVALID_REQUEST, got %#v", err)
	}

	// Control: naming the Project session makes the same output readable.
	value, err := f.s.serverTool(t.Context(), f.user, mainbotJob, call{Name: outputTool.Name, Arguments: obj{"outputId": f.outputID, "sessionId": f.project.ID}})
	if err != nil {
		t.Fatalf("tool_output with sessionId: %v", err)
	}
	if got := value.(obj)["content"]; got != "project tool output" {
		t.Fatalf("unexpected content with sessionId: %v", got)
	}
}

// TestToolOutputOwnSessionFallback keeps the normal Project-session path: when
// no sessionId is supplied, the caller's own session is used and an existing
// snapshot is still readable.
func TestToolOutputOwnSessionFallback(t *testing.T) {
	f := newOutputFixture(t)
	projectJob := job{Request: submission{Session: f.project.ID}}

	value, err := f.s.serverTool(t.Context(), f.user, projectJob, call{Name: outputTool.Name, Arguments: obj{"outputId": f.outputID}})
	if err != nil {
		t.Fatalf("tool_output in the owning session: %v", err)
	}
	if got := value.(obj)["content"]; got != "project tool output" {
		t.Fatalf("unexpected content in the owning session: %v", got)
	}
}

// TestToolOutputMissingSnapshotWithSessionID distinguishes a missing snapshot
// from the missing-scope case: a valid-shaped outputId that does not exist in
// the specified session reports a plain not-found error.
func TestToolOutputMissingSnapshotWithSessionID(t *testing.T) {
	f := newOutputFixture(t)
	mainbotJob := job{Agent: mainbot, Request: submission{Session: f.chat.ID}}
	missingID := strings.Repeat("ab", 32) // Valid shape, never written.

	_, err := f.s.serverTool(t.Context(), f.user, mainbotJob, call{Name: outputTool.Name, Arguments: obj{"outputId": missingID, "sessionId": f.project.ID}})
	if err == nil {
		t.Fatal("expected an error for a missing snapshot")
	}
	if err.Error() != "Output snapshot not found in the specified session" {
		t.Fatalf("unexpected error for a missing snapshot: %q", err)
	}
}

// TestToolOutputBogusSessionIDYieldsNoContent verifies that an unknown session
// cannot be used to read or infer another session's content.
func TestToolOutputBogusSessionIDYieldsNoContent(t *testing.T) {
	f := newOutputFixture(t)
	mainbotJob := job{Agent: mainbot, Request: submission{Session: f.chat.ID}}

	_, err := f.s.serverTool(t.Context(), f.user, mainbotJob, call{Name: outputTool.Name, Arguments: obj{"outputId": f.outputID, "sessionId": "ses_does_not_exist"}})
	if err == nil {
		t.Fatal("expected an error for an unknown session")
	}
	if err.Error() != "Output snapshot not found in the specified session" {
		t.Fatalf("unexpected error for an unknown session: %q", err)
	}
}

// TestToolOutputCrossSessionDeniedForProjectAgent keeps the mainbot-only
// restriction: a Project agent naming any other session is rejected before any
// lookup, so a foreign or bogus sessionId yields no content.
func TestToolOutputCrossSessionDeniedForProjectAgent(t *testing.T) {
	f := newOutputFixture(t)
	projectJob := job{Request: submission{Session: f.project.ID}}

	for _, session := range []string{f.chat.ID, "ses_does_not_exist"} {
		_, err := f.s.serverTool(t.Context(), f.user, projectJob, call{Name: outputTool.Name, Arguments: obj{"outputId": f.outputID, "sessionId": session}})
		if err == nil {
			t.Fatalf("expected cross-session read to be denied for session %q", session)
		}
		if err.Error() != "Output belongs to another session" {
			t.Fatalf("unexpected error for session %q: %q", session, err)
		}
	}
}
