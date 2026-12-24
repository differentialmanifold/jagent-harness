package harness

import (
	"slices"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
)

func TestImageInputDefaultsAndOptOut(t *testing.T) {
	ctx := t.Context()
	s := newAuthFixtureWithModel(t, model.Client{
		Config: model.Config{Model: "initial", Window: 2048},
		HTTP:   model.NewHTTPClient(time.Minute, nil),
	}).s
	const owner = "local"
	cat, err := s.catalog(ctx, owner)
	if err != nil || !slices.Equal(cat.Models[0].Inputs, []string{"text", "image"}) {
		t.Fatalf("initial model inputs: %v, %v", cat.Models, err)
	}
	cat.Models[0].Inputs = []string{"text"}
	if _, err := s.saveCatalog(ctx, owner, cat); err != nil {
		t.Fatal(err)
	}
	if _, err := s.manageModels(ctx, owner, "models.add", obj{
		"revision": 1, "model": obj{"id": "assistant", "name": "Assistant", "model": "second"},
	}); err != nil {
		t.Fatal(err)
	}
	cat, err = s.catalog(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	// Omitting the field on an edit preserves the opt-out. A new profile gets both inputs.
	cat.Models[0].Inputs = nil
	added := cat.Models[0]
	added.ID, added.Name, added.Model = "api", "API", "third"
	cat.Models = append(cat.Models, added)
	if _, err := s.saveCatalog(ctx, owner, cat); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"default": false, "assistant": true, "api": true} {
		client, err := s.selectedModel(ctx, owner, id)
		if err != nil || client.Config.Images != want {
			t.Fatalf("image input for %s: got %t, want %t, err %v", id, client.Config.Images, want, err)
		}
	}
	if id, err := s.imageModel(ctx, owner, "", true); err != nil || id != "assistant" {
		t.Fatalf("expected first enabled image model, got %q, %v", id, err)
	}
}
