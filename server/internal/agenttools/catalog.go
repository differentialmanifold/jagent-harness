// Package agenttools owns the built-in personal Agent schemas and action policy.
package agenttools

import (
	"embed"
	"encoding/json"
	"maps"
	"slices"
)

type Action struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Enabled     bool     `json:"enabled"`
	Restricted  bool     `json:"restricted,omitempty"`
	Keys        []string `json:"disabledKeys"`
}

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Enabled     bool           `json:"enabled"`
	Parameters  map[string]any `json:"parametersSchema"`
	Actions     []Action       `json:"actions"`
}

type Operation struct {
	Name        string         `json:"operation"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"argumentsSchema"`
}

//go:embed personal-tools.json operations.json
var definitions embed.FS

var tools = load[[]Tool]("personal-tools.json")
var operations = load[map[string][]Operation]("operations.json")

func load[T any](path string) T {
	data, err := definitions.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		panic(path + ": " + err.Error())
	}
	return v
}

func Resources() []string { return slices.Sorted(maps.Keys(operations)) }

// Operations returns read-only descriptions for one management resource.
func Operations(resource string) []Operation { return operations[resource] }

type Policy struct {
	PrimaryAgent bool
	Disabled     []string
}

func (p Policy) visible(tool string) bool { return tool != "harness" || p.PrimaryAgent }

func (p Policy) restricted(tool string, a Action) bool {
	return !p.PrimaryAgent && tool == "agents" && a.Name == "create"
}

func (p Policy) enabled(tool string, a Action) bool {
	if p.restricted(tool, a) {
		return false
	}
	return !slices.Contains(p.Disabled, tool) && !slices.ContainsFunc(a.Keys, func(key string) bool {
		return slices.Contains(p.Disabled, key)
	})
}

// Allows checks a dispatched call without building a model-facing catalog.
func (p Policy) Allows(tool, action string) bool {
	if !p.visible(tool) {
		return false
	}
	for _, t := range tools {
		if t.Name == tool {
			return slices.ContainsFunc(t.Actions, func(a Action) bool {
				return a.Name == action && p.enabled(tool, a)
			})
		}
	}
	return false
}

// Catalog copies the fields that depend on the profile. All other schema data
// stays read-only and is shared between concurrent model and Console requests.
func (p Policy) Catalog() []Tool {
	out := make([]Tool, 0, len(tools))
	for _, t := range tools {
		if !p.visible(t.Name) {
			continue
		}
		t.Actions = slices.Clone(t.Actions)
		enabled := make([]string, 0, len(t.Actions))
		for i, a := range t.Actions {
			t.Actions[i].Restricted = p.restricted(t.Name, a)
			t.Actions[i].Enabled = p.enabled(t.Name, a)
			if t.Actions[i].Enabled {
				enabled = append(enabled, a.Name)
			}
		}
		t.Enabled = len(enabled) > 0
		t.Parameters = maps.Clone(t.Parameters)
		props := maps.Clone(t.Parameters["properties"].(map[string]any))
		action := maps.Clone(props["action"].(map[string]any))
		action["enum"] = enabled
		props["action"] = action
		t.Parameters["properties"] = props
		out = append(out, t)
	}
	return out
}
