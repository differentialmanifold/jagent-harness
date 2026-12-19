package agenttools

import (
	"slices"
	"testing"
)

func TestCatalogMatchesDispatch(t *testing.T) {
	all := Policy{PrimaryAgent: true}
	restricted := Policy{Disabled: []string{"projects_create", "tasks", "memory_patch"}}
	for _, tc := range []struct{ tool, action string }{
		{"agents", "create"}, {"harness", "execute"}, {"projects", "open"}, {"tasks", "list"}, {"memory", "edit"},
	} {
		if !all.Allows(tc.tool, tc.action) || restricted.Allows(tc.tool, tc.action) {
			t.Fatalf("unexpected policy for %s.%s", tc.tool, tc.action)
		}
	}
	if all.Allows("unknown", "read") || all.Allows("memory", "unknown") || !restricted.Allows("projects", "list") {
		t.Fatal("unexpected action permissions")
	}
	for name, policy := range map[string]Policy{"JAgent": all, "worker": restricted} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			catalog := policy.Catalog()
			if slices.ContainsFunc(catalog, func(tool Tool) bool { return tool.Name == "harness" }) != policy.PrimaryAgent {
				t.Fatal("unexpected visibility for management")
			}
			for _, tool := range catalog {
				enum := tool.Parameters["properties"].(map[string]any)["action"].(map[string]any)["enum"].([]string)
				if tool.Enabled != (len(enum) > 0) {
					t.Errorf("inconsistent enabled flag for %s", tool.Name)
				}
				for _, a := range tool.Actions {
					if a.Restricted != (!policy.PrimaryAgent && tool.Name == "agents" && a.Name == "create") {
						t.Errorf("incorrect restriction on %s.%s", tool.Name, a.Name)
					}
					if a.Enabled != slices.Contains(enum, a.Name) || a.Enabled != policy.Allows(tool.Name, a.Name) {
						t.Errorf("catalog and dispatch disagree on %s.%s", tool.Name, a.Name)
					}
				}
			}
		})
	}
}
