package harness

import (
	"errors"
	"strings"
	"testing"
)

func TestToolOutputSessionScope(t *testing.T) {
	t.Setenv("JAGENT_OUTPUT_DIR", t.TempDir())
	const owner, project, chat = "user", "project-session", "JAgent-chat"
	ref, err := writeOutput(owner, project, strings.NewReader("project output"), "")
	if err != nil {
		t.Fatal(err)
	}
	if ref["sessionId"] != project {
		t.Fatalf("snapshot sessionId = %v, want %s", ref["sessionId"], project)
	}

	projectJob := job{Request: submission{Session: project}}
	primaryJob := job{Agent: primaryAgentID, Request: submission{Session: chat}}
	repairJob := primaryJob
	repairJob.RepairTarget = project
	id := ref["outputId"]
	for _, tc := range []struct {
		name      string
		job       job
		args      obj
		wantError string
	}{
		{"own session by default", projectJob, obj{"outputId": id}, ""},
		{"JAgent uses snapshot reference", primaryJob, obj{"outputId": id, "sessionId": ref["sessionId"]}, ""},
		{"assigned recovery target", repairJob, obj{"outputId": id, "sessionId": project}, ""},
		{"missing scope", primaryJob, obj{"outputId": id}, "Output not found in the current session. For a snapshot from another session, pass its sessionId."},
		{"unknown session", primaryJob, obj{"outputId": id, "sessionId": "unknown"}, "Output snapshot not found in this session"},
		{"absent in own session", projectJob, obj{"outputId": strings.Repeat("0", 64)}, "Output snapshot not found in this session"},
		{"cross-session denied", projectJob, obj{"outputId": id, "sessionId": chat}, "Output belongs to another session"},
		{"unassigned recovery target", repairJob, obj{"outputId": id, "sessionId": "other"}, "Unassigned recovery target"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := (&Server{}).serverTool(t.Context(), owner, tc.job, call{Name: outputTool.Name, Arguments: tc.args})
			if tc.wantError != "" {
				var p *problem
				if !errors.As(err, &p) || p.Code != "INVALID_REQUEST" || p.Message != tc.wantError {
					t.Fatalf("got %v, want INVALID_REQUEST with %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			page := got.(obj)
			if page["content"] != "project output" || page["sessionId"] != project {
				t.Fatalf("unexpected output page: %v", page)
			}
		})
	}
}
