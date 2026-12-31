package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestRecoveryChatIsReadOnly(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	if err := f.s.ensurePrimaryAgent(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	var session string
	err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		chat, err := newConversation(ctx, tx, "local", primaryAgentID, "Recovery")
		if err != nil {
			return err
		}
		session = chat.ID
		if err := enqueue(ctx, tx, "local", receipt{ID: "repair", Agent: primaryAgentID, Session: session, Source: repairSource}); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status='DONE' WHERE id='repair'")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "personal/agents/agent_primary/conversations/" + session
	if code, body := f.bearer(t, "POST", path, `{"text":"continue"}`); code != 400 || !strings.Contains(string(body), "read-only") {
		t.Fatalf("posting to a recovery chat: %d %s", code, body)
	}
}

func TestPrimaryAgentRepairsItsOwnConversation(t *testing.T) {
	for _, mode := range []string{"preflight", "preflight-partial", "preflight-partial-restart", "provider", "restart", "user-text", "rejected-after-repair"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()

			db, err := store.Open(ctx, "sqlite:"+filepath.Join(root, "db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			// Count only repair model calls, excluding background incident analysis.
			if _, err := db.Exec("UPDATE harness_evolution SET enabled=false"); err != nil {
				t.Fatal(err)
			}
			const owner = "local"
			const large = "blocker-"
			var rejects, repairs, recoveryCalls atomic.Int32
			partial := strings.HasPrefix(mode, "preflight-partial")
			blocked := make(chan struct{})
			var chat string
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Messages []model.Message }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				var reply = model.Message{Role: "assistant", Content: "continued"}
				recovery := strings.Contains(messageText(req.Messages[0]), "repairing a paused conversation")
				if recovery {
					recoveryCalls.Add(1)
					if mode == "preflight" && !strings.Contains(messageText(req.Messages[1]), "large (") {
						t.Error("recovery was not given the large tool result's message ID")
					}
				}
				if recovery && (mode == "restart" && recoveryCalls.Load() == 1 || mode == "preflight-partial-restart" && recoveryCalls.Load() == 2) {
					close(blocked)
					<-r.Context().Done()
					return
				}
				if recovery && (req.Messages[len(req.Messages)-1].Role != "tool" || partial) {
					editID := "large"
					if partial && repairs.Load() == 0 {
						editID = "small"
					} else if partial && req.Messages[len(req.Messages)-1].Role == "tool" {
						var progress struct {
							Remaining int `json:"estimatedTokensStillToFree"`
						}
						if err := json.Unmarshal([]byte(messageText(req.Messages[len(req.Messages)-1])), &progress); err != nil || progress.Remaining <= 0 {
							t.Error("expected a remaining input deficit after the first edit")
						}
					}
					args := obj{"action": "execute", "operation": "agents.repairConversation", "arguments": obj{"sessionId": chat, "messageId": editID, "content": "The check passed.", "reason": "Repeated diagnostic output"}}
					reply.Content = nil
					reply.Calls = []model.Call{{ID: "repair", Type: "function", Function: model.Function{Name: "harness", Arguments: jsonString(args)}}}
					repairs.Add(1)
				} else if !recovery {
					for _, m := range req.Messages {
						if strings.Contains(messageText(m), large) || mode == "rejected-after-repair" {
							rejects.Add(1)
							w.WriteHeader(400)
							fmt.Fprint(w, `{"error":{"code":"context_length_exceeded"}}`)
							return
						}
					}
				}
				json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": reply}}})
			}))
			defer provider.Close()
			window := 128000
			if strings.HasPrefix(mode, "preflight") {
				// Exercise the repair chat itself. Adaptive compaction can now
				// fit this history before a preflight rejection occurs.
				t.Setenv("JAGENT_COMPACTION_ENABLED", "false")
				window = 16000
			}
			client := model.Client{Config: model.Config{Model: "fixture", BaseURL: provider.URL, Window: window, Attempts: 1}, HTTP: provider.Client()}
			if _, err = db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','local',true,'test',0)"); err != nil {
				t.Fatal(err)
			}
			start := func() (*Server, context.CancelFunc) {
				lifetime, cancel := context.WithCancel(ctx)
				s, e := New(lifetime, db, client, Source{})
				if e != nil {
					t.Fatal(e)
				}
				return s, cancel
			}
			if mode == "preflight" {
				// The conversation needs a repair while holding the only slot.
				t.Setenv("JAGENT_MAX_CONCURRENT_RUNS", "1")
			}
			s, cancel := start()
			defer func() { cancel(); s.Wait() }()
			if err = s.ensurePrimaryAgent(ctx, owner); err != nil {
				t.Fatal(err)
			}
			if err = db.QueryRow("SELECT id FROM harness_conversations WHERE agent=$1", primaryAgentID).Scan(&chat); err != nil {
				t.Fatal(err)
			}
			previous := job{Request: submission{Run: "old", Session: chat}}
			err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
				m := model.Message{Role: "user", Content: strings.Repeat(large, 8000)}
				if mode != "user-text" {
					if err := record(ctx, tx, owner, previous, "turn", model.Message{Role: "assistant", Calls: []model.Call{{ID: "read_once", Type: "function", Function: model.Function{Name: "read", Arguments: "{}"}}}}, nil); err != nil {
						return err
					}
					m.Role, m.CallID = "tool", "read_once"
				}
				if err := record(ctx, tx, owner, previous, "turn", m, obj{"messageId": "large", "status": "SUCCEEDED"}); err != nil {
					return err
				}
				if partial {
					call := model.Call{ID: "read_small", Type: "function", Function: model.Function{Name: "read", Arguments: "{}"}}
					if err := record(ctx, tx, owner, previous, "turn", model.Message{Role: "assistant", Calls: []model.Call{call}}, nil); err != nil {
						return err
					}
					if err := record(ctx, tx, owner, previous, "turn", model.Message{Role: "tool", CallID: call.ID, Content: strings.Repeat("small", 600)}, obj{"messageId": "small", "status": "SUCCEEDED"}); err != nil {
						return err
					}
				}
				return enqueue(ctx, tx, owner, receipt{ID: "u1", Run: "original", Source: "USER", Agent: primaryAgentID, Session: chat, Text: "Continue the task"})
			})
			if err != nil {
				t.Fatal(err)
			}
			s.signal("personal-work")
			if mode == "restart" || mode == "preflight-partial-restart" {
				select {
				case <-blocked:
				case <-time.After(8 * time.Second):
					t.Fatal("recovery did not start")
				}
				cancel()
				s.Wait()
				s, cancel = start()
			}
			deadline := time.Now().Add(12 * time.Second)
			for {
				r, err := getReceipt(ctx, db, owner, "u1")
				if err != nil {
					t.Fatal(err)
				}
				if r.Status == "DONE" {
					if mode == "rejected-after-repair" || r.Answer != "continued" {
						t.Fatal(r.Answer)
					}
					break
				}
				if mode == "rejected-after-repair" && r.Status == "FAILED" && strings.Contains(r.Error, "after JAgent recovery") {
					break
				}
				if r.Status == "FAILED" || time.Now().After(deadline) {
					t.Fatalf("receipt %s: %s", r.Status, r.Error)
				}
				time.Sleep(15 * time.Millisecond)
			}
			expectedRejects := int32(1)
			expectedEdits := int32(1)
			if partial {
				expectedEdits = 2
			}
			if strings.HasPrefix(mode, "preflight") {
				expectedCalls := expectedEdits
				if mode == "preflight-partial-restart" {
					expectedCalls++
				}
				if recoveryCalls.Load() != expectedCalls {
					t.Fatalf("got %d diagnosis calls for %d necessary edits", recoveryCalls.Load(), expectedEdits)
				}
				expectedRejects = 0
			} else if mode == "rejected-after-repair" {
				expectedRejects = 2
			}
			if repairs.Load() != expectedEdits || rejects.Load() != expectedRejects {
				t.Fatalf("repairs=%d provider rejects=%d", repairs.Load(), rejects.Load())
			}
			var edited, shown string
			err = db.QueryRow("SELECT m.body,t.body FROM harness_messages m JOIN harness_transcripts t ON t.owner=m.owner AND t.id=m.id WHERE m.id='large'").Scan(&edited, &shown)
			if err != nil || !strings.Contains(edited, "The check passed.") || !strings.Contains(shown, "The check passed.") {
				t.Fatalf("history mismatch: %v", err)
			}
			var count int
			if err = db.QueryRow("SELECT COUNT(*) FROM harness_conversations WHERE agent=$1", primaryAgentID).Scan(&count); err != nil || count != 2 {
				t.Fatalf("visible conversations %d: %v", count, err)
			}
		})
	}
}

type recoveryTurnRig struct {
	s      *Server
	db     *sql.DB
	j      job
	target string
	output string
	calls  atomic.Int32
}

func newRecoveryTurnRig(t *testing.T, reply func(call int32) model.Message) *recoveryTurnRig {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()

	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "false")
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(root, "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := &recoveryTurnRig{db: db}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, httpReq *http.Request) {
		var req struct{ Tools []json.RawMessage }
		if err := json.NewDecoder(httpReq.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		call := r.calls.Add(1)
		if (len(req.Tools) > 0) != (call <= maxRepairTurns) {
			t.Errorf("model call %d received %d tool definitions", call, len(req.Tools))
		}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": reply(call)}}})
	}))
	t.Cleanup(provider.Close)
	client := model.Client{Config: model.Config{Model: "fixture", BaseURL: provider.URL, Window: 128000, Attempts: 1}, HTTP: provider.Client()}
	lifetime, cancel := context.WithCancel(ctx)
	s, err := New(lifetime, db, client, Source{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); s.Wait() })
	const owner = "local"
	if _, err = db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','local',true,'test',0)"); err != nil {
		t.Fatal(err)
	}
	if err = s.ensurePrimaryAgent(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT id FROM harness_conversations WHERE agent=$1", primaryAgentID).Scan(&r.target); err != nil {
		t.Fatal(err)
	}
	var work conversation
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		work, err = newConversation(ctx, tx, owner, primaryAgentID, "Recovery run")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ref, err := writeOutput(ctx, db, owner, r.target, "diagnostic snapshot")
	if err != nil {
		t.Fatal(err)
	}
	r.output = str(ref, "outputId")
	const run = "run_recovery_turns"
	r.j = job{Agent: primaryAgentID, RepairTarget: r.target, Status: "RUNNING", Request: submission{Run: run, Session: work.ID, Messages: []input{{Role: "user", Content: "Continue the task"}}}}
	if _, err = db.Exec("INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at,worker_id) VALUES($1,$2,$3,'','RUNNING',false,$4,'','[]',0,$5)", owner, run, work.ID, jsonString(r.j), s.worker); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO harness_run_models(owner,id,config,timeout) VALUES($1,$2,$3,$4)", owner, run, jsonString(client.Config), int64(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	const inbox = "inbox_recovery_turns"
	receiptBody := receipt{ID: inbox, Agent: primaryAgentID, Session: work.ID, Source: "USER", Run: run, Text: "Continue the task"}
	if _, err = db.Exec("INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run,worker_id) VALUES($1,$2,$3,$4,'USER',$5,'RUNNING','','',0,$6,$7)", owner, inbox, primaryAgentID, work.ID, jsonString(receiptBody), run, s.worker); err != nil {
		t.Fatal(err)
	}
	r.s = s
	return r
}

func (r *recoveryTurnRig) diagnostic(call int32) model.Message {
	return model.Message{Role: "assistant", Calls: []model.Call{{ID: fmt.Sprintf("call-%d", call), Type: "function", Function: model.Function{Name: outputTool.Name, Arguments: jsonString(obj{"sessionId": r.target, "outputId": r.output})}}}}
}

func TestRecoveryBoundaryAllowsFinalText(t *testing.T) {
	var rig *recoveryTurnRig
	rig = newRecoveryTurnRig(t, func(call int32) model.Message {
		if call <= maxRepairTurns {
			return rig.diagnostic(call)
		}
		return model.Message{Role: "assistant", Content: "recovered answer"}
	})
	res, err := rig.s.advance("local", rig.j, rig.j.Request.Messages)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "COMPLETED" || res.Answer != "recovered answer" {
		t.Fatalf("status %s answer %q", res.Status, res.Answer)
	}
	if err = rig.s.finish(t.Context(), "local", rig.j, res); err != nil {
		t.Fatal(err)
	}
	r, err := getReceipt(t.Context(), rig.db, "local", "inbox_recovery_turns")
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "DONE" || r.Answer != "recovered answer" {
		t.Fatalf("receipt %s answer %q", r.Status, r.Answer)
	}
	if got := rig.calls.Load(); got != maxRepairTurns+1 {
		t.Fatalf("model calls %d, want %d", got, maxRepairTurns+1)
	}
}

func TestRecoveryBoundaryRejectsToolReply(t *testing.T) {
	var rig *recoveryTurnRig
	rig = newRecoveryTurnRig(t, func(call int32) model.Message { return rig.diagnostic(call) })
	_, err := rig.s.advance("local", rig.j, rig.j.Request.Messages)
	p := problemFor(err)
	if err == nil || p.Status != 409 || p.Code != "CONTEXT_RECOVERY_FAILED" || p.Message != "Recovery exceeded 16 diagnostic turns" {
		t.Fatalf("got %v, want 409 CONTEXT_RECOVERY_FAILED", err)
	}
	if got := rig.calls.Load(); got != maxRepairTurns+1 {
		t.Fatalf("model calls %d, want %d", got, maxRepairTurns+1)
	}
	var tools int
	if err = rig.db.QueryRow("SELECT COUNT(*) FROM harness_messages m JOIN harness_message_meta x ON x.owner=m.owner AND x.id=m.id WHERE m.owner=$1 AND m.run=$2 AND x.role='tool'", "local", rig.j.Request.Run).Scan(&tools); err != nil {
		t.Fatal(err)
	}
	if tools != maxRepairTurns {
		t.Fatalf("executed %d diagnostic tools, want %d", tools, maxRepairTurns)
	}
}

func TestProjectOutputSettingsAndIsolation(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{db: db}
	admin := job{Agent: primaryAgentID}
	const user = "user"
	project, err := s.newProjectSession(ctx, user, "", sessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.newProjectSession(ctx, user, "", sessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	invoke := func(owner string, j job, session string, n float64) (any, error) {
		a := obj{"sessionId": session}
		if n != 0 {
			a["bytes"] = n
		}
		return s.manage(ctx, owner, j, obj{"operation": "projects.outputLimit", "arguments": a})
	}
	if _, err = invoke(user, job{}, project.ID, 2048); err == nil {
		t.Fatal("ordinary agent changed settings")
	}
	if _, err = invoke("another-user", admin, project.ID, 2048); err == nil {
		t.Fatal("cross-user configuration")
	}
	if _, err = invoke(user, admin, project.ID, 1024.5); err == nil {
		t.Fatal("fractional byte limit")
	}
	saved, err := invoke(user, admin, project.ID, 262144)
	if err != nil || saved.(obj)["bytes"] != 262144 {
		t.Fatalf("update: %v %v", saved, err)
	}
	saved, err = invoke(user, admin, other.ID, 0)
	if err != nil || saved.(obj)["bytes"] != 131072 {
		t.Fatalf("independent default: %v %v", saved, err)
	}

	ref, err := writeOutput(ctx, db, user, project.ID, "private")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.readOutput(ctx, "another-user", admin, obj{"sessionId": project.ID, "outputId": ref["outputId"]}); err == nil {
		t.Fatal("cross-user snapshot")
	}
	if _, err = s.readOutput(ctx, user, job{Request: submission{Session: other.ID}}, obj{"sessionId": project.ID, "outputId": ref["outputId"]}); err == nil {
		t.Fatal("cross-session snapshot")
	}
}
