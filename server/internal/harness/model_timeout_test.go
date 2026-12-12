package harness

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestProfileTimeoutStaysIdleAcrossARun(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_TIMEOUT_MS", "")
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
	if _, err = db.Exec(`INSERT INTO harness_projects(owner,id,agent,name,runner,workspace,tools) VALUES('owner','p','','demo','','','[]')`); err != nil {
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
	if reviewTimeout(restored) != 9*time.Second {
		t.Fatalf("review deadline %s", reviewTimeout(restored))
	}
}
