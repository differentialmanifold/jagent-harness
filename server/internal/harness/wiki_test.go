package harness

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func TestAccountWikiIsShared(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	const owner = "local"
	if err := f.s.ensurePrimaryAgent(ctx, owner); err != nil {
		t.Fatal(err)
	}
	colleague := agentProfile{ID: "agent_colleague", Name: "Colleague", Disabled: []string{}, Enabled: true, Revision: 1}
	if _, err := f.db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES($1,$2,1,$3,true)", owner, colleague.ID, jsonString(colleague)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('other','Other',true,$1,0)", store.Hash("other-token")); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ensurePrimaryAgent(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	edit := obj{"action": "memory.add", "category": "fact", "content": "The shared dock uses a blue key.", "wikiPath": "Harbor/dock.md", "keywords": []string{"dock"}, "revision": 1, "reason": "Shared fact"}
	if code, body := f.bearer(t, "POST", "personal/agents/agent_primary/knowledge", jsonString(edit)); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	hits, err := wiki.Search(ctx, f.db, owner, "dock", 0, 5)
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Content, "blue key") {
		t.Fatalf("search %+v %v", hits, err)
	}
	code, body := f.bearer(t, "GET", "personal/agents/agent_primary/wiki", "")
	var directory struct{ Files []wiki.File }
	if code != 200 || json.Unmarshal(body, &directory) != nil || len(directory.Files) != 1 || directory.Files[0].Path != "Harbor/dock.md" || strings.Contains(string(body), "blue key") {
		t.Fatalf("directory %d %s", code, body)
	}
	code, body = f.bearer(t, "GET", "personal/agents/agent_primary/wiki/"+directory.Files[0].ID, "")
	if code != 200 || !strings.Contains(string(body), "blue key") {
		t.Fatalf("file %d %s", code, body)
	}
	prompt := func(account, agent, query string) string {
		t.Helper()
		_, text, _, err := f.s.projectPrompt(ctx, account, job{Agent: agent, Request: submission{Messages: []input{{Role: "user", Content: query}}}})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for _, agent := range []string{primaryAgentID, colleague.ID, ""} {
		if text := prompt(owner, agent, "Where is the dock key?"); !strings.Contains(text, "blue key") {
			t.Fatalf("prompt for %q missed the shared wiki", agent)
		}
	}
	if text := prompt("other", primaryAgentID, "Where is the dock key?"); strings.Contains(text, "blue key") {
		t.Fatal("wiki leaked to another account")
	}
	isolated, err := wiki.Search(ctx, f.db, "other", "dock", 0, 5)
	if err != nil || len(isolated) != 0 {
		t.Fatalf("other search %+v %v", isolated, err)
	}
}
