package harness

import (
	"database/sql"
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
	for _, test := range []struct{ account, agent string }{
		{owner, primaryAgentID}, {owner, colleague.ID}, {owner, ""}, {"other", primaryAgentID},
	} {
		session, err := f.s.newProjectSession(ctx, test.account, test.agent, sessionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		j := job{Agent: test.agent, Request: submission{Session: session.ID, Run: store.Secret("run_")}}
		messages := recordTestInput(t, f.s, test.account, j, input{Role: "user", Content: "Where is the dock key?"})
		if strings.Contains(messageText(messages[0]), "blue key") || strings.Contains(jsonString(messages[1:]), "blue key") != (test.account == owner) {
			t.Fatalf("wrong wiki context for %+v", test)
		}
	}
	isolated, err := wiki.Search(ctx, f.db, "other", "dock", 0, 5)
	if err != nil || len(isolated) != 0 {
		t.Fatalf("other search %+v %v", isolated, err)
	}
}

func TestWikiSnapshotAcrossToolTurns(t *testing.T) {
	ctx := t.Context()
	db, open := replicaDB(t)
	p := contextPolicy{recent: 20}
	a, b := &Server{db: db, compaction: p}, &Server{db: open(), compaction: p}
	const owner = "local"
	if err := a.ensurePrimaryAgent(ctx, owner); err != nil {
		t.Fatal(err)
	}
	j := job{Agent: primaryAgentID, Request: submission{Run: "run"}}
	if err := db.QueryRow("SELECT id FROM harness_conversations WHERE owner=$1", owner).Scan(&j.Request.Session); err != nil {
		t.Fatal(err)
	}
	save := func(content string) {
		t.Helper()
		if err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
			return wiki.Put(ctx, tx, owner, wiki.Entry{ID: "dock", Agent: j.Agent, Path: "Harbor/dock.md", Keywords: []string{"dock"}, Content: content})
		}); err != nil {
			t.Fatal(err)
		}
	}
	question := input{Role: "user", Content: "dock"}
	first := recordTestInput(t, a, owner, j, question)
	save("Use a blue key.")
	if strings.Contains(jsonString(preparedTestMessages(t, b, owner, j)), "blue key") {
		t.Fatal("retried an empty lookup")
	}
	second := recordTestInput(t, b, owner, j, question)
	if len(second) <= len(first) || jsonString(second[:len(first)]) != jsonString(first) || !strings.Contains(jsonString(second[len(first):]), "blue key") {
		t.Fatal("new input must append fresh matches without rewriting the prefix")
	}
	save("Use a red key.")
	after := recordTestInput(t, a, owner, j, input{Role: "tool", CallID: "lookup", Content: "dock"})
	if len(after) != len(second)+1 || jsonString(after[:len(second)]) != jsonString(second) {
		t.Fatal("tool result changed the message context")
	}
	result, err := b.personalTool(ctx, owner, j, call{Name: "memory", Arguments: obj{"action": "read", "query": "dock"}})
	if err != nil || !strings.Contains(jsonString(result), "red key") {
		t.Fatal("explicit search missed the current wiki", err)
	}
	wakeup := recordTestInput(t, a, owner, j, input{Role: "user", source: "PROJECT", Content: "[PROJECT] dock"})
	if strings.Contains(jsonString(wakeup), "red key") {
		t.Fatal("background event triggered another lookup")
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM harness_transcripts WHERE body LIKE '%blue key%'").Scan(&count); err != nil || count != 0 {
		t.Fatal("wiki snapshot in public transcript", err)
	}
}
