package harness

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestProfileTimeoutStaysIdleAcrossARun(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	redirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	base := model.NewHTTPClient(120*time.Second, &http.Client{CheckRedirect: redirect})
	s := &Server{db: db, model: model.Client{Config: model.Config{BaseURL: "https://example.com/v1", Model: "demo", Window: 2048, Stream: true}, HTTP: base}}
	cat, err := s.catalog(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if cat.Models[0].Timeout != 120 {
		t.Fatalf("bootstrap timeout %d", cat.Models[0].Timeout)
	}
	cat.Models[0].Timeout = 9
	if _, err = s.saveCatalog(ctx, "owner", cat); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO harness_projects(owner,id,agent,name,device_id,workspace,tools) VALUES('owner','p','','demo','','','[]')`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO harness_sessions(owner,id,project,title,created_at,updated_at) VALUES('owner','s','p','t',0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.enqueueRun(ctx, "owner", submission{Session: "s", Run: "run_idle", Messages: []input{{Role: "user", Content: "hi"}}}, "", nil); err != nil {
		t.Fatal(err)
	}
	var stored int64
	if err = db.QueryRowContext(ctx, "SELECT timeout FROM harness_run_models WHERE owner=$1 AND id=$2", "owner", "run_idle").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != int64(9*time.Second) {
		t.Fatalf("stored timeout %d", stored)
	}
	restored, err := s.runModel(ctx, "owner", "run_idle")
	if err != nil {
		t.Fatal(err)
	}
	if restored.HTTP.Timeout != 0 || model.ConfiguredTimeout(restored.HTTP) != 9*time.Second {
		t.Fatalf("restored timeout=%s configured=%s", restored.HTTP.Timeout, model.ConfiguredTimeout(restored.HTTP))
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = restored.HTTP.CheckRedirect(req, nil); err != http.ErrUseLastResponse {
		t.Fatalf("redirect policy: %v", err)
	}
}

func TestBackgroundModelStreamsUseIdleLimit(t *testing.T) {
	for _, name := range []string{"submit_review", "submit_dream"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for range 7 {
					fmt.Fprint(w, ": working\n\n")
					w.(http.Flusher).Flush()
					time.Sleep(200 * time.Millisecond)
				}
				args := `{"action":"none"}`
				if name == "submit_dream" {
					args = `{"insights":"Test assumptions."}`
				}
				call := model.Call{ID: "test", Type: "function", Function: model.Function{Name: name, Arguments: args}}
				fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", jsonString(obj{"choices": []obj{{"delta": obj{"tool_calls": []model.Call{call}}}}}))
			}))
			defer provider.Close()
			client := model.Client{Config: model.Config{BaseURL: provider.URL, Model: "test", Stream: true, Window: 128000, Attempts: 1}, HTTP: model.NewHTTPClient(time.Second, provider.Client())}
			if name == "submit_review" {
				f := newReviewFixture(t, "", "", "")
				f.server.model = client
				if _, err := f.review(t, f.defaultEvidence()); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := submitDream(t.Context(), client, "", nil, "Curate"); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
