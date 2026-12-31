package harness

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/mcp"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func resourceFixture(t *testing.T) (*authFixture, session) {
	t.Helper()
	f := newAuthFixture(t)
	if err := f.s.ensurePrimaryAgent(t.Context(), "local"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO harness_projects(owner,id,agent,name,device_id,workspace,tools) VALUES ('local','project_a',$1,'Project','','','["bash"]')`, primaryAgentID); err != nil {
		t.Fatal(err)
	}
	ss, err := f.s.newProjectSession(t.Context(), "local", primaryAgentID, sessionOptions{ProjectID: "project_a"})
	if err != nil {
		t.Fatal(err)
	}
	return f, ss
}
func dispatchSelection(t *testing.T, f *authFixture, ss session, args obj) {
	t.Helper()
	v, err := f.s.planResources(t.Context(), "local", ss, args)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Transaction(t.Context(), f.db, func(tx *sql.Tx) error { return saveSelection(t.Context(), tx, "local", ss, v) }); err != nil {
		t.Fatal(err)
	}
}
func toggleResource(t *testing.T, f *authFixture, kind, name string, enabled bool) {
	t.Helper()
	status, body := f.bearer(t, "PUT", "personal/agents/agent_primary/resources", jsonString(obj{"kind": kind, "name": name, "enabled": enabled}))
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
}
func TestVisualizationWithoutBash(t *testing.T) {
	ctx := t.Context()
	f, ss := resourceFixture(t)
	const path = "skills/visualization/SKILL.md"
	agent := job{Agent: primaryAgentID}
	_, prompt, err := f.s.personalPrompt(ctx, "local", agent)
	if err != nil || !strings.Contains(prompt, "Observable Plot") || strings.Contains(prompt, "Plot.plot(") {
		t.Fatalf("expected only the visualization description in the catalog: %v", err)
	}
	read := call{Name: "skills", Arguments: obj{"action": "read", "path": path}}
	value, err := f.s.personalTool(ctx, "local", agent, read)
	if err != nil || !strings.Contains(str(value.(obj), "content"), "```visualization") {
		t.Fatalf("read built-in visualization Skill: %v", err)
	}
	if _, err := f.db.Exec("UPDATE harness_projects SET tools='[]' WHERE id='project_a'"); err != nil {
		t.Fatal(err)
	}
	dispatchSelection(t, f, ss, obj{"skills": []string{"visualization"}})
	project := job{Request: submission{Session: ss.ID}}
	load := call{Name: "skill", Arguments: obj{"path": path}}
	content, err := f.s.serverTool(ctx, "local", project, load)
	if err != nil || content != value.(obj)["content"] {
		t.Fatalf("Project must be able to read the same Skill without bash: %v", err)
	}
	toggleResource(t, f, "skill", "visualization", false)
	if _, err = f.s.serverTool(ctx, "local", project, load); err == nil {
		t.Fatal("Project retained a disabled Skill")
	}
	_, prompt, err = f.s.personalPrompt(ctx, "local", agent)
	if err != nil || strings.Contains(prompt, "Observable Plot") {
		t.Fatalf("disabled Skill remained in the catalog: %v", err)
	}
}

func TestBrowserGrantsAreExplicitAndIsolated(t *testing.T) {
	ctx := t.Context()
	f, ss := resourceFixture(t)
	check := func(id string, want ...string) {
		t.Helper()
		res, err := f.s.projectResources(ctx, "local", id)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, m := range manifests(res.files) {
			names = append(names, str(m, "name"))
		}
		if !slices.Equal(names, want) {
			t.Fatalf("got %v, want %v", names, want)
		}
	}
	check(ss.ID)
	dispatchSelection(t, f, ss, obj{"skills": []string{"browser-research"}})
	check(ss.ID, "browser-research", "playwright-cli")
	if _, err := f.db.Exec("UPDATE harness_projects SET tools='[]' WHERE id='project_a'"); err != nil {
		t.Fatal(err)
	}
	check(ss.ID)
	if _, err := f.s.planResources(ctx, "local", ss, obj{"skills": []string{"browser-research"}}); err == nil {
		t.Fatal("missing bash")
	}
	if _, err := f.db.Exec(`UPDATE harness_projects SET tools='["bash"]' WHERE id='project_a'`); err != nil {
		t.Fatal(err)
	}
	sibling, err := f.s.newProjectSession(ctx, "local", primaryAgentID, sessionOptions{ProjectID: ss.Project})
	if err != nil {
		t.Fatal(err)
	}
	check(sibling.ID)
	toggleResource(t, f, "skill", "playwright-cli", false)
	check(ss.ID)
	for _, name := range []string{"browser-research", "playwright-cli", "jagent-help", "unknown"} {
		if _, err := f.s.planResources(ctx, "local", ss, obj{"skills": []string{name}}); err == nil {
			t.Errorf("unexpected grant: %s", name)
		}
	}
	tools, prompt, err := f.s.personalPrompt(ctx, "local", job{Agent: primaryAgentID})
	if err != nil || strings.Contains(prompt, "playwright-cli") || strings.Contains(prompt, "browser-research") {
		t.Fatalf("hidden resource in dispatch catalog: %v", err)
	}
	for _, tool := range tools {
		if tool.Name == "skill" {
			t.Fatal("Agent received Project skill tool")
		}
	}
	for _, tool := range []string{"skills", "skill"} {
		value, err := f.s.personalTool(ctx, "local", job{Agent: primaryAgentID}, call{Name: tool, Arguments: obj{"action": "read", "path": "skills/playwright-cli/SKILL.md"}})
		if err == nil && value.(obj)["content"] != nil {
			t.Fatal("read bypassed user selection")
		}
	}
	catalog, err := f.s.resourceCatalog(ctx, "local", "agent_other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.resolve([]string{"browser-research"}); err != nil {
		t.Fatal("agent isolation", err)
	}
	toggleResource(t, f, "skill", "playwright-cli", true)
	dispatchSelection(t, f, ss, obj{"skills": []string{"playwright-cli"}})
	check(ss.ID, "playwright-cli")
	dispatchSelection(t, f, ss, obj{})
	check(ss.ID)
}

func TestSkillMCPActivationAndRevocation(t *testing.T) {
	ctx := t.Context()
	f, ss := resourceFixture(t)
	var discoveries, executions atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     int
			Method string
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
			return
		}
		var result obj
		switch msg.Method {
		case "tools/call":
			executions.Add(1)
			result = obj{"content": []obj{{"type": "text", "text": "In transit"}}}
		case "tools/list":
			discoveries.Add(1)
			result = obj{"tools": []obj{{"name": "find", "description": "Find a shipment", "inputSchema": obj{"type": "object"}}, {"name": "edit", "inputSchema": obj{"type": "object"}}}}
		default:
			t.Errorf("unexpected call: %s", msg.Method)
		}
		result["resultType"] = "complete"
		json.NewEncoder(w).Encode(obj{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}))
	defer service.Close()
	const skill = "skills/shipping/SKILL.md"
	const manifest = "---\nname: shipping\ndescription: Track a parcel\ntool_dependencies:\n  - server: carrier\n    tools: [find]\n---\nPRIVATE INSTRUCTIONS"
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		if err := writeFile(ctx, tx, "local", "agent/"+primaryAgentID, skill, manifest, ""); err != nil {
			return err
		}
		return writeFile(ctx, tx, "local", "agent/"+primaryAgentID, "skills/shipping/docs.md", "tracking reference", "")
	}); err != nil {
		t.Fatal(err)
	}
	config := obj{"mcpServers": obj{"other": obj{"url": service.URL, "exposure": "on_skill"}, "carrier": obj{"url": service.URL, "exposure": "on_skill", "description": "Parcel lookup", "headers": obj{"Authorization": "secret-header"}}}}
	if _, err := f.db.Exec("INSERT INTO harness_mcp(owner,scope,content) VALUES('local',$1,$2)", "agent/"+primaryAgentID, jsonString(config)); err != nil {
		t.Fatal(err)
	}
	j := job{Request: submission{Session: ss.ID}}
	agent := job{Agent: primaryAgentID}
	_, prompt, err := f.s.personalPrompt(ctx, "local", agent)
	if err != nil || !strings.Contains(prompt, "Parcel lookup") || !strings.Contains(prompt, "Track a parcel") || strings.Contains(prompt, "PRIVATE INSTRUCTIONS") || strings.Contains(prompt, service.URL) || strings.Contains(prompt, "secret-header") {
		t.Fatalf("invalid planning metadata %v", err)
	}
	check := func(j job, want ...string) {
		t.Helper()
		_, _, resources, err := f.s.projectPrompt(ctx, "local", j)
		if err != nil {
			t.Fatal(err)
		}
		tools, err := f.s.mcpCatalog(ctx, "local", j.Request.Session, resources, nil)
		if err != nil || len(tools) != len(want) {
			t.Fatalf("unexpected catalog %v %v", tools, err)
		}
		for _, name := range want {
			if _, ok := tools[name]; !ok {
				t.Errorf("missing %s", name)
			}
		}
	}
	check(agent)
	if _, err := f.s.planResources(ctx, "local", ss, obj{"mcpServers": []string{"carrier"}}); err == nil {
		t.Fatal("linked server granted directly")
	}
	load := func(path string) error {
		_, err := f.s.serverTool(ctx, "local", j, call{Name: "skill", Arguments: obj{"path": path}})
		return err
	}
	if load(skill) == nil {
		t.Fatal("ungranted Skill readable")
	}
	dispatchSelection(t, f, ss, obj{"skills": []string{"shipping"}})
	if err := load("skills/shipping/docs.md"); err != nil {
		t.Fatal(err)
	}
	check(j)
	if discoveries.Load() != 0 {
		t.Fatal("discovery during planning, delegation or reference read")
	}
	if err := load(skill); err != nil {
		t.Fatal(err)
	}
	check(j, mcp.ModelName("carrier", "find"))
	check(agent)
	if discoveries.Load() != 1 {
		t.Fatal("unrelated server contacted")
	}
	res, err := f.s.projectResources(ctx, "local", ss.ID)
	if err != nil {
		t.Fatal(err)
	}
	old, err := f.s.mcpCatalog(ctx, "local", ss.ID, res, nil)
	if err != nil {
		t.Fatal(err)
	}
	find := old[mcp.ModelName("carrier", "find")]
	if raw, err := f.s.callRemote(ctx, "local", ss.ID, find, obj{}); err != nil || !strings.Contains(string(raw), "In transit") {
		t.Fatal("granted tool call failed", err)
	}
	toggleResource(t, f, "mcp", "carrier", false)
	if _, err = f.s.callRemote(ctx, "local", ss.ID, find, obj{}); err == nil || executions.Load() != 1 {
		t.Fatal("revoked tool executed")
	}
	check(j)
	if load(skill) == nil {
		t.Fatal("disabled MCP still available via dependency")
	}
	_, prompt, err = f.s.personalPrompt(ctx, "local", agent)
	if err != nil || strings.Contains(prompt, "carrier") || strings.Contains(prompt, "shipping") {
		t.Fatal("disabled dependencies leaked through a Skill", err)
	}
	toggleResource(t, f, "mcp", "carrier", true)
	dispatchSelection(t, f, ss, obj{})
	dispatchSelection(t, f, ss, obj{"skills": []string{"shipping"}})
	check(j)
	if err := load(skill); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE harness_knowledge SET content=$1 WHERE path=$2", strings.ReplaceAll(manifest, "[find]", "[find, edit]"), skill); err != nil {
		t.Fatal(err)
	}
	check(j)
	if err := load(skill); err != nil {
		t.Fatal(err)
	}
	check(j, mcp.ModelName("carrier", "find"), mcp.ModelName("carrier", "edit"))
	register := func(args obj) error {
		_, err := f.s.personalTool(ctx, "local", agent, call{Name: "mcp", Arguments: args})
		return err
	}
	add := obj{"action": "add", "name": "direct", "description": "Parcel updates", "url": service.URL, "enabledTools": []string{"find", "edit"}}
	if err := register(add); err != nil {
		t.Fatal(err)
	}
	if register(add) == nil {
		t.Fatal("overwrote existing server")
	}
	_, beforeDiscovery, err := f.s.personalPrompt(ctx, "local", agent)
	if err != nil || !strings.Contains(beforeDiscovery, "Parcel updates") {
		t.Fatal("missing configured MCP description", err)
	}
	dispatchSelection(t, f, ss, obj{"mcpTools": []string{"direct/find"}})
	check(j, mcp.ModelName("direct", "find"))
	if _, err := f.s.planResources(ctx, "local", ss, obj{"mcpTools": []string{"direct/delete"}}); err == nil {
		t.Fatal("allowlist bypass")
	}
	_, prompt, err = f.s.personalPrompt(ctx, "local", agent)
	if err != nil || prompt != beforeDiscovery || strings.Contains(prompt, "Find a shipment") {
		t.Fatal("MCP discovery changed the system prompt", err)
	}
	count := discoveries.Load()
	listed, err := f.s.personalTool(ctx, "local", agent, call{Name: "mcp", Arguments: obj{"action": "list"}})
	if err != nil || !strings.Contains(jsonString(listed), "Find a shipment") || strings.Contains(jsonString(listed), "secret-header") || discoveries.Load() != count {
		t.Fatal("expected safe cached metadata without network access", err)
	}
	if register(obj{"action": "add", "name": "carrier", "url": service.URL, "description": "replacement"}) == nil {
		t.Fatal("replaced existing Agent MCP config")
	}
	if register(obj{"action": "add", "name": "leak", "url": service.URL + "?token=secret", "description": "test"}) == nil {
		t.Fatal("registered credentials")
	}
	// A Skill can request another tool on the same server. Only the
	// explicitly named one is eager until the Project reads the Skill.
	if _, err := f.db.Exec("UPDATE harness_knowledge SET content=$1 WHERE path=$2", strings.NewReplacer("carrier", "direct", "[find]", "[edit]").Replace(manifest), skill); err != nil {
		t.Fatal(err)
	}
	dispatchSelection(t, f, ss, obj{"skills": []string{"shipping"}, "mcpTools": []string{"direct/find"}})
	check(j, mcp.ModelName("direct", "find"))
	if err := load(skill); err != nil {
		t.Fatal(err)
	}
	check(j, mcp.ModelName("direct", "find"), mcp.ModelName("direct", "edit"))
	if _, err := f.db.Exec("INSERT INTO harness_tool_settings(owner,skill) VALUES('local',false)"); err != nil {
		t.Fatal(err)
	}
	check(j, mcp.ModelName("direct", "find"))
	if load(skill) == nil {
		t.Fatal("read disabled Skill")
	}
	toggleResource(t, f, "mcp", "direct", false)
	check(j)
}

func TestAgentSkillRegistrationAndDependencies(t *testing.T) {
	f, ss := resourceFixture(t)
	ctx := t.Context()
	save := func(name, content string) error {
		p, err := getProfile(ctx, f.db, "local", primaryAgentID)
		if err != nil {
			return err
		}
		_, err = f.s.personalTool(ctx, "local", job{Agent: primaryAgentID}, call{Name: "skills", Arguments: obj{
			"action": "save", "path": "skills/" + name + "/SKILL.md", "content": content, "reason": "tested workflow", "revision": p.Revision,
		}})
		return err
	}
	if err := save("runbook", "# Inspect logs\nPRIVATE"); err != nil {
		t.Fatal(err)
	}
	dispatchSelection(t, f, ss, obj{"skills": []string{"runbook"}})
	if _, prompt, err := f.s.personalPrompt(ctx, "local", job{Agent: primaryAgentID}); err != nil || !strings.Contains(prompt, "Inspect logs") || strings.Contains(prompt, "PRIVATE") {
		t.Fatal("expected heading metadata only", err)
	}
	toggleResource(t, f, "skill", "runbook", false)
	if save("runbook", "replacement") == nil {
		t.Fatal("edited hidden Skill")
	}
	manage := func(op string, args obj) (any, error) {
		return f.s.manage(ctx, "local", job{Agent: primaryAgentID}, obj{"action": "execute", "operation": op, "arguments": args})
	}
	for _, op := range []string{"agents.changes", "agents.skills"} {
		rows, err := manage(op, obj{"agentId": primaryAgentID})
		if err != nil || strings.Contains(jsonString(rows), "runbook") {
			t.Fatal("management disclosed hidden Skill", op, err)
		}
	}
	if _, err := manage("knowledge.write", obj{"scope": "agent-global", "path": "skills/runbook/SKILL.md", "content": "replacement"}); err == nil {
		t.Fatal("management overrode hidden Skill")
	}
	for name, dep := range map[string]string{"a": "b", "b": "a", "c": "missing"} {
		if err := save(name, "---\nskill_dependencies: ["+dep+"]\n---\n"); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a", "c", "runbook"} {
		if _, err := f.s.planResources(ctx, "local", ss, obj{"skills": []string{"playwright-cli", name}}); err == nil {
			t.Fatal("accepted partial grant", name)
		}
	}
}
