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

func TestMainbotRepairsItsOwnConversation(t *testing.T) {
	for _, mode := range []string{"preflight", "provider", "restart", "user-text", "rejected-after-repair"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			t.Setenv("JAGENT_OUTPUT_DIR", filepath.Join(root, "outputs"))
			db, err := store.Open(ctx, "sqlite:"+filepath.Join(root, "db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			const owner = "local"
			const large = "blocker-"
			var rejects, repairs, attempts atomic.Int32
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
				if recovery && mode == "restart" && attempts.Add(1) == 1 {
					close(blocked)
					<-r.Context().Done()
					return
				}
				if recovery && req.Messages[len(req.Messages)-1].Role != "tool" {
					args := obj{"action": "execute", "operation": "agents.repairConversation", "arguments": obj{"sessionId": chat, "messageId": "large", "content": "The check passed.", "reason": "Repeated diagnostic output"}}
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
			if mode == "preflight" {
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
			s, cancel := start()
			defer func() { cancel(); s.Wait() }()
			if err = s.ensureMain(ctx, owner); err != nil {
				t.Fatal(err)
			}
			if err = db.QueryRow("SELECT id FROM harness_conversations WHERE agent=$1", mainbot).Scan(&chat); err != nil {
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
				return enqueue(ctx, tx, owner, receipt{ID: "u1", Run: "original", Source: "USER", Agent: mainbot, Session: chat, Text: "Continue the task"})
			})
			if err != nil {
				t.Fatal(err)
			}
			s.signal("personal-work")
			if mode == "restart" {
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
				if mode == "rejected-after-repair" && r.Status == "FAILED" && strings.Contains(r.Error, "after mainbot recovery") {
					break
				}
				if r.Status == "FAILED" || time.Now().After(deadline) {
					t.Fatalf("receipt %s: %s", r.Status, r.Error)
				}
				time.Sleep(15 * time.Millisecond)
			}
			expectedRejects := int32(1)
			if mode == "preflight" {
				expectedRejects = 0
			} else if mode == "rejected-after-repair" {
				expectedRejects = 2
			}
			if repairs.Load() != 1 || rejects.Load() != expectedRejects {
				t.Fatalf("repairs=%d provider rejects=%d", repairs.Load(), rejects.Load())
			}
			var edited, shown string
			err = db.QueryRow("SELECT m.body,t.body FROM harness_messages m JOIN harness_transcripts t ON t.owner=m.owner AND t.id=m.id WHERE m.id='large'").Scan(&edited, &shown)
			if err != nil || !strings.Contains(edited, "The check passed.") || !strings.Contains(shown, "The check passed.") {
				t.Fatalf("history mismatch: %v", err)
			}
			var count int
			if err = db.QueryRow("SELECT COUNT(*) FROM harness_conversations WHERE agent=$1", mainbot).Scan(&count); err != nil || count != 2 {
				t.Fatalf("visible conversations %d: %v", count, err)
			}
		})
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
	admin := job{Agent: mainbot}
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
	t.Setenv("JAGENT_OUTPUT_DIR", t.TempDir())
	ref, err := writeOutput(user, project.ID, strings.NewReader("private"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = readOutput(ctx, "another-user", admin, obj{"sessionId": project.ID, "outputId": ref["outputId"]}); err == nil {
		t.Fatal("cross-user snapshot")
	}
	if _, err = readOutput(ctx, user, job{Request: submission{Session: other.ID}}, obj{"sessionId": project.ID, "outputId": ref["outputId"]}); err == nil || err.Error() != "Output belongs to another session" {
		t.Fatalf("cross-session snapshot: %v", err)
	}
}
