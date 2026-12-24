package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
)

type profile struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Model               string   `json:"model"`
	Description         string   `json:"description"`
	Provider            string   `json:"provider"`
	BaseURL             string   `json:"baseUrl"`
	APIKey              string   `json:"apiKey"`
	Window              int      `json:"contextWindowTokens"`
	MaxCompletionTokens int      `json:"maxCompletionTokens,omitempty"`
	Temperature         *float64 `json:"temperature"`
	Timeout             int      `json:"timeoutSeconds"`
	Stream              bool     `json:"streamEnabled"`
	Usage               bool     `json:"includeUsage"`
	Enabled             bool     `json:"enabled"`
	Configured          bool     `json:"credentialsConfigured"`
	Inputs              []string `json:"inputTypes"`
	Capabilities        []string `json:"capabilities"`
}
type catalog struct {
	Revision int       `json:"revision"`
	Source   string    `json:"source"`
	Default  string    `json:"defaultModelId"`
	Models   []profile `json:"models"`
}

func defaultModelInputs() []string { return []string{"text", "image"} }

func (s *Server) catalog(ctx context.Context, owner string) (catalog, error) {
	var raw string
	var out catalog
	err := s.db.QueryRowContext(ctx, "SELECT content FROM harness_models WHERE owner=$1", owner).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		cfg := s.model.Config
		p := profile{
			ID: "default", Name: cfg.Model, Model: cfg.Model, Provider: "openai-compatible",
			BaseURL: cfg.BaseURL, APIKey: cfg.Key, Configured: cfg.Key != "" || cfg.UseExecCredential,
			Window: cfg.Window, MaxCompletionTokens: cfg.MaxCompletionTokens, Temperature: cfg.Temperature,
			Timeout: int(model.ConfiguredTimeout(s.model.HTTP).Seconds()), Stream: cfg.Stream, Usage: cfg.IncludeUsage,
			Enabled: true, Inputs: defaultModelInputs(), Capabilities: []string{},
		}
		return catalog{Source: "bootstrap", Default: p.ID, Models: []profile{p}}, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &out)
	}
	return out, err
}
func (s *Server) usesExecCredential(p profile) bool {
	return s.model.Config.UseExecCredential && p.APIKey == "" &&
		(p.BaseURL == "" || model.SameBaseURL(p.BaseURL, s.model.Config.BaseURL))
}

func (s *Server) safeCatalog(cat catalog) catalog {
	cat.Models = slices.Clone(cat.Models)
	for i := range cat.Models {
		cat.Models[i].Configured = cat.Models[i].APIKey != "" || s.usesExecCredential(cat.Models[i])
		cat.Models[i].APIKey = ""
	}
	return cat
}
func (s *Server) selectedModel(ctx context.Context, owner, id string) (model.Client, error) {
	cat, err := s.catalog(ctx, owner)
	if err != nil {
		return model.Client{}, err
	}
	if id == "" {
		id = cat.Default
	}
	for _, p := range cat.Models {
		if p.ID == id && p.Enabled {
			client := s.model
			client.Config.Model = p.Model
			client.Config.UseExecCredential = s.usesExecCredential(p)
			client.Config.Window = p.Window
			client.Config.MaxCompletionTokens = p.MaxCompletionTokens
			client.Config.Images = slices.Contains(p.Inputs, "image")
			client.Config.Temperature = p.Temperature
			client.Config.Stream = p.Stream
			client.Config.IncludeUsage = p.Usage
			if p.BaseURL != "" {
				client.Config.BaseURL = p.BaseURL
				client.Config.Key = p.APIKey
			}
			client.HTTP = model.NewHTTPClient(time.Duration(p.Timeout)*time.Second, s.model.HTTP)
			return client, nil
		}
	}
	return model.Client{}, invalid("Unknown or disabled model")
}
func (s *Server) modelRoutes() {
	s.route("GET /providers", business, func(c *request) (any, error) {
		client, err := s.selectedModel(c.Context(), c.id(), "")
		if err != nil {
			return nil, err
		}
		return obj{"providers": []string{"openai-compatible"}, "activeProvider": "openai-compatible", "model": client.Config.Model, "baseUrl": client.Config.BaseURL, "apiKeyConfigured": client.Config.Key != "" || client.Config.UseExecCredential, "contextWindowTokens": client.Config.Window}, nil
	})
	s.route("GET /models", business, func(c *request) (any, error) {
		cat, err := s.catalog(c.Context(), c.id())
		return s.safeCatalog(cat), err
	})
	s.route("POST /models", business, func(c *request) (any, error) {
		var cat catalog
		if err := c.body(&cat); err != nil {
			return nil, err
		}
		return s.saveCatalog(c.Context(), c.id(), cat)
	})
	s.route("POST /models/{id}/test", business, func(c *request) (any, error) {
		return s.testModel(c.Context(), c.id(), c.PathValue("id"))
	})
}

func (s *Server) saveCatalog(ctx context.Context, owner string, cat catalog) (any, error) {
	old, err := s.catalog(ctx, owner)
	if err != nil {
		return nil, err
	}
	if old.Revision != cat.Revision {
		return nil, invalid("Model settings changed; reload before saving")
	}
	previous := make(map[string]profile, len(old.Models))
	for _, p := range old.Models {
		previous[p.ID] = p
	}
	enabled := false
	seen := map[string]bool{}
	for i := range cat.Models {
		p := &cat.Models[i]
		prev, exists := previous[p.ID]
		if p.Inputs == nil {
			if exists {
				p.Inputs = prev.Inputs
			} else {
				p.Inputs = defaultModelInputs()
			}
		}
		if seen[p.ID] || !toolName.MatchString(p.ID) || p.Provider != "openai-compatible" || strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Model) == "" || p.Window < 1024 || p.Window > 10000000 || p.Timeout < 1 || p.Timeout > 3600 || !slices.Contains(p.Inputs, "text") {
			return nil, invalid("Invalid model profile")
		}
		if p.MaxCompletionTokens < 0 || p.MaxCompletionTokens >= p.Window {
			return nil, invalid("Output token limit must be smaller than the context window")
		}
		seen[p.ID] = true
		if p.ID == cat.Default && p.Enabled {
			enabled = true
		}
		if p.BaseURL != "" {
			u, err := url.Parse(p.BaseURL)
			if err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
				return nil, invalid("Invalid model URL")
			}
		} else if p.APIKey != "" {
			return nil, invalid("Set a model URL for this key")
		}
		if p.APIKey == "" && exists && model.SameBaseURL(prev.BaseURL, p.BaseURL) {
			p.APIKey = prev.APIKey
		}
	}
	if !enabled {
		return nil, invalid("Choose an enabled default model")
	}
	cat.Revision++
	cat.Source = "database"
	res, err := s.db.ExecContext(ctx, `INSERT INTO harness_models(owner,revision,content) VALUES($1,$2,$3) ON CONFLICT(owner) DO UPDATE SET revision=excluded.revision,content=excluded.content WHERE harness_models.revision=excluded.revision-1`, owner, cat.Revision, jsonString(cat))
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if n == 0 {
		return nil, invalid("Model settings changed; reload before saving")
	}
	return s.safeCatalog(cat), err
}
func (s *Server) testModel(ctx context.Context, owner, id string) (any, error) {
	m, err := s.selectedModel(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	reply, err := m.TestConnection(ctx)
	if err != nil {
		return nil, invalid(err.Error())
	}
	return obj{"modelId": id, "reply": reply, "testedInputTypes": []string{"text"}, "note": "Text connection tested. Configured image input support has not been verified."}, nil
}

func (s *Server) runModel(ctx context.Context, owner, run string) (model.Client, error) {
	client := s.model
	var raw string
	var timeout int64
	if err := s.db.QueryRowContext(ctx, "SELECT config,timeout FROM harness_run_models WHERE owner=$1 AND id=$2", owner, run).Scan(&raw, &timeout); err != nil {
		return client, err
	}
	client.HTTP = model.NewHTTPClient(time.Duration(timeout), s.model.HTTP)
	client.Config = model.Config{}
	err := json.Unmarshal([]byte(raw), &client.Config)
	return client, err
}
