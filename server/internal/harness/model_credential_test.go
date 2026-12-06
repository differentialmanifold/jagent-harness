package harness

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestServerModelCredentialScope(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "INSERT INTO harness_users(id,name,token_hash,active,created_at) VALUES('owner','name','hash',true,0)")
	if err != nil {
		t.Fatal(err)
	}
	const baseURL = "http://model.example/v1"
	s := &Server{db: db, model: model.Client{Config: model.Config{BaseURL: baseURL, Model: "demo", Window: 2048, UseExecCredential: true}, HTTP: &http.Client{Timeout: time.Second}}}
	client, err := s.selectedModel(ctx, "owner", "")
	if err != nil || !client.Config.UseExecCredential {
		t.Fatalf("bootstrap model should use exec credentials: %v", err)
	}
	cat, err := s.catalog(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []profile{
		{ID: "inherited", Name: "inherited", Model: "demo", BaseURL: "", Provider: "openai-compatible", Window: 2048, Timeout: 1, Enabled: true, Inputs: []string{"text"}},
		{ID: "slash", Name: "slash", Model: "demo", BaseURL: baseURL + "/", Provider: "openai-compatible", Window: 2048, Timeout: 1, Enabled: true, Inputs: []string{"text"}},
		{ID: "other", Name: "other", Model: "demo", BaseURL: "http://other.example/v1", Provider: "openai-compatible", Window: 2048, Timeout: 1, Enabled: true, Inputs: []string{"text"}},
		{ID: "static", Name: "static", Model: "demo", BaseURL: baseURL, APIKey: "owner-key", Provider: "openai-compatible", Window: 2048, Timeout: 1, Enabled: true, Inputs: []string{"text"}},
	} {
		cat.Models = append(cat.Models, p)
	}
	if _, err := s.saveCatalog(ctx, "owner", cat); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"default": true, "inherited": true, "other": false, "slash": true, "static": false} {
		client, err := s.selectedModel(ctx, "owner", id)
		if err != nil || client.Config.UseExecCredential != want {
			t.Fatalf("exec credential selection for %q: %t, %v", id, client.Config.UseExecCredential, err)
		}
	}

	// Editing only the trailing slash on a masked profile must keep its explicit key.
	cat, err = s.catalog(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	cat = s.safeCatalog(cat)
	for i := range cat.Models {
		if cat.Models[i].ID == "static" {
			cat.Models[i].BaseURL += "/"
		}
	}
	if _, err := s.saveCatalog(ctx, "owner", cat); err != nil {
		t.Fatal(err)
	}
	static, err := s.selectedModel(ctx, "owner", "static")
	if err != nil || static.Config.Key != "owner-key" || static.Config.UseExecCredential {
		t.Fatalf("saved model lost its explicit credential: %v", err)
	}

	template, err := s.selectedModel(ctx, "owner", "default")
	if err != nil {
		t.Fatal(err)
	}
	current := jsonString(template.Config)
	legacy := strings.Replace(current, `,"useExecCredential":true`, "", 1)
	if current == legacy {
		t.Fatal("run snapshot did not record exec selection")
	}
	for id, snapshot := range map[string]string{"exec": current, "old": legacy} {
		if _, err := db.ExecContext(ctx, "INSERT INTO harness_run_models(owner,id,config,timeout) VALUES($1,$2,$3,$4)", "owner", id, snapshot, int64(time.Second)); err != nil {
			t.Fatal(err)
		}
		client, err := s.runModel(ctx, "owner", id)
		if err != nil || client.Config.UseExecCredential != (id == "exec") {
			t.Fatalf("exec credential restoration for %q: %t, %v", id, client.Config.UseExecCredential, err)
		}
	}
	changed, err := model.NewExecCredentialSource(baseURL+"/different", filepath.Join(t.TempDir(), "unused"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for name, execAuth := range map[string]*model.ExecCredentialSource{"missing": nil, "changed URL": changed} {
		t.Run(name, func(t *testing.T) {
			client, err := s.runModel(ctx, "owner", "exec")
			if err != nil {
				t.Fatal(err)
			}
			client.ExecAuth = execAuth
			if _, err := client.TestConnection(ctx); err == nil || !strings.Contains(err.Error(), "plugin is not configured") {
				t.Fatalf("expected plugin scope error on resume, got %v", err)
			}
		})
	}
}
