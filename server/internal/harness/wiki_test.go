package harness

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func TestReplaceWikiTextSkipsBlankPieces(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	replace := func(content string) {
		t.Helper()
		if err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
			return replaceWikiText(ctx, tx, "owner", "agent", content)
		}); err != nil {
			t.Fatal(err)
		}
	}
	replace("para1\n\npara2")
	docs, err := wiki.List(ctx, db, "owner")
	if err != nil || len(docs) != 2 {
		t.Fatalf("docs %+v %v", docs, err)
	}
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		for _, doc := range docs {
			if doc.Content == "para1" {
				doc.Keywords = []string{"kept"}
				return wiki.Put(ctx, tx, "owner", doc, false)
			}
		}
		t.Fatal("missing para1")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	docs, err = wiki.List(ctx, db, "owner")
	if err != nil {
		t.Fatal(err)
	}
	before := map[string]wiki.Entry{}
	for _, doc := range docs {
		before[doc.Content] = doc
	}
	replace("para1\n\n\n\npara2\n\n")
	docs, err = wiki.List(ctx, db, "owner")
	if err != nil || len(docs) != 2 || wiki.Text(docs) != "para1\n\npara2" {
		t.Fatalf("text %q docs %+v %v", wiki.Text(docs), docs, err)
	}
	for _, doc := range docs {
		if strings.TrimSpace(doc.Content) == "" {
			t.Fatalf("blank entry %+v", doc)
		}
		old := before[doc.Content]
		if doc.ID != old.ID || doc.Version != old.Version || doc.Agent != old.Agent {
			t.Fatalf("lost metadata: %+v vs %+v", doc, old)
		}
		if doc.Content == "para1" && !slices.Equal(doc.Keywords, []string{"kept"}) {
			t.Fatalf("keywords %+v", doc.Keywords)
		}
	}
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		return wiki.Put(ctx, tx, "owner", wiki.Entry{ID: "blank", Agent: "agent", Content: "\n\n", Version: 1}, true)
	}); err != nil {
		t.Fatal(err)
	}
	visible, err := wiki.List(ctx, db, "owner")
	if err != nil || len(visible) != 2 || strings.Contains(wiki.Text(visible), "\n\n\n\n") {
		t.Fatalf("blank still visible: %q %+v %v", wiki.Text(visible), visible, err)
	}
	if err = migrateWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	var blanks int
	if err = db.QueryRow("SELECT count(*) FROM harness_wiki WHERE trim(content)='' OR content=$1", "\n\n").Scan(&blanks); err != nil || blanks != 0 {
		t.Fatalf("blank rows left: %d %v", blanks, err)
	}
}

func TestLegacyMemoryMergesWithoutBlankEntries(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	insert := func(id, memory string) {
		t.Helper()
		p := agentProfile{ID: id, Name: id, Memory: memory, Disabled: []string{}, Enabled: true, Revision: 1}
		if _, err := db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES('acct',$1,1,$2,true)", id, jsonString(p)); err != nil {
			t.Fatal(err)
		}
	}
	insert("a", "para1\n\n\n\npara2\n\n")
	insert("b", "para2\n\n\n\npara3")
	if err = migrateWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	docs, err := wiki.List(ctx, db, "acct")
	if err != nil || wiki.Text(docs) != "para1\n\npara2\n\npara3" {
		t.Fatalf("merged %q %+v %v", wiki.Text(docs), docs, err)
	}
	for _, id := range []string{"a", "b"} {
		p, err := getAgent(ctx, db, "acct", id)
		if err != nil || p.Memory != "para1\n\npara2\n\npara3" {
			t.Fatalf("%s memory %q %v", id, p.Memory, err)
		}
		var raw string
		if err = db.QueryRow("SELECT profile FROM harness_agents WHERE owner='acct' AND id=$1", id).Scan(&raw); err != nil || strings.Contains(raw, "para1") {
			t.Fatalf("profile memory remains: %s %v", raw, err)
		}
	}
	if err = migrateWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	docs, err = wiki.List(ctx, db, "acct")
	if err != nil || wiki.Text(docs) != "para1\n\npara2\n\npara3" {
		t.Fatalf("replay %q %v", wiki.Text(docs), err)
	}
}

func TestPerAgentWikiBecomesAccountWiki(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err = db.Exec("DROP TABLE harness_wiki_terms"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DROP TABLE harness_wiki"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE harness_wiki (
 owner TEXT NOT NULL, agent TEXT NOT NULL, id TEXT NOT NULL, position BIGINT NOT NULL,
 content TEXT NOT NULL, keywords TEXT NOT NULL, topic TEXT NOT NULL, length INTEGER NOT NULL,
 version BIGINT NOT NULL, pending BOOLEAN NOT NULL, PRIMARY KEY(owner,agent,id)
)`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE harness_wiki_terms (
 owner TEXT NOT NULL, agent TEXT NOT NULL, term TEXT NOT NULL, id TEXT NOT NULL, frequency INTEGER NOT NULL, keyword BOOLEAN NOT NULL,
 PRIMARY KEY(owner,agent,term,id)
)`); err != nil {
		t.Fatal(err)
	}
	insert := func(owner, agent, id string, position int, content, keywords string, pending int) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO harness_wiki(owner,agent,id,position,content,keywords,topic,length,version,pending)
 VALUES($1,$2,$3,$4,$5,$6,'fact',1,7,$7)`, owner, agent, id, position, content, keywords, pending)
		if err != nil {
			t.Fatal(err)
		}
	}
	insert("acct", "agent_a", "a1", 0, "alpha notes", `["alias"]`, 0)
	insert("acct", "agent_a", "a2", 1, "second alpha", `[]`, 1)
	insert("acct", "agent_a", "blank", 2, "  ", `[]`, 1)
	insert("acct", "agent_b", "same", 0, "beta notes", `[]`, 1)
	insert("acct", "agent_a", "same", 3, "kept first", `[]`, 0)
	insert("other", "agent_a", "o1", 0, "secret plans", `[]`, 1)
	change := jsonString(obj{"id": "change_1", "agentId": "agent_b", "path": "wiki/same", "reason": "rename me", "beforeEntry": obj{"id": "same", "content": "beta notes"}})
	if _, err = db.Exec("INSERT INTO harness_changes(owner,id,agent,revision,body) VALUES('acct','change_1','agent_b',1,$1)", change); err != nil {
		t.Fatal(err)
	}
	if err = migrateWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	docs, err := wiki.List(ctx, db, "acct")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, doc := range docs {
		if strings.TrimSpace(doc.Content) == "" {
			t.Fatalf("blank survived: %+v", doc)
		}
		got = append(got, doc.Agent+":"+doc.Content)
		if doc.Content == "alpha notes" && (!slices.Equal(doc.Keywords, []string{"alias"}) || doc.Topic != "fact" || doc.Version != 7) {
			t.Fatalf("metadata %+v", doc)
		}
	}
	want := []string{"agent_a:alpha notes", "agent_a:second alpha", "agent_a:kept first", "agent_b:beta notes"}
	if !slices.Equal(got, want) {
		t.Fatalf("order %v", got)
	}
	other, err := wiki.List(ctx, db, "other")
	if err != nil || len(other) != 1 || other[0].Content != "secret plans" {
		t.Fatalf("other account %+v %v", other, err)
	}
	hits, err := wiki.Search(ctx, db, "acct", "secret", 0, 5)
	if err != nil || len(hits) != 0 {
		t.Fatalf("secret leaked: %+v %v", hits, err)
	}
	var raw string
	if err = db.QueryRow("SELECT body FROM harness_changes WHERE id='change_1'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var body obj
	if json.Unmarshal([]byte(raw), &body) != nil || str(body, "path") != "wiki/same~agent_b" || str(body["beforeEntry"].(map[string]any), "id") != "same~agent_b" {
		t.Fatalf("change id not rewritten: %s", raw)
	}
	if err = migrateWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	again, err := wiki.List(ctx, db, "acct")
	if err != nil || wiki.Text(again) != wiki.Text(docs) {
		t.Fatalf("replay changed the wiki: %q %v", wiki.Text(again), err)
	}
}

func TestAccountWikiIsShared(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	const owner = "local"
	if err := f.s.ensureMain(ctx, owner); err != nil {
		t.Fatal(err)
	}
	colleague := agentProfile{ID: "agent_colleague", Name: "Colleague", Disabled: []string{}, Enabled: true, Revision: 1}
	if _, err := f.db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES($1,$2,1,$3,true)", owner, colleague.ID, jsonString(colleague)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('other','Other',true,$1,0)", store.Hash("other-token")); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ensureMain(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	edit := obj{"action": "memory.add", "category": "fact", "content": "The shared dock uses a blue key.", "keywords": []string{"dock"}, "revision": 1, "reason": "Shared fact"}
	if code, body := f.bearer(t, "POST", "personal/agents/mainbot/knowledge", jsonString(edit)); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	main, err := getAgent(ctx, f.db, owner, mainbot)
	if err != nil {
		t.Fatal(err)
	}
	otherAgent, err := getAgent(ctx, f.db, owner, colleague.ID)
	if err != nil || otherAgent.Memory != main.Memory || !strings.Contains(otherAgent.Memory, "blue key") {
		t.Fatalf("colleague memory %q main %q %v", otherAgent.Memory, main.Memory, err)
	}
	hits, err := wiki.Search(ctx, f.db, owner, "dock", 0, 5)
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Content, "blue key") {
		t.Fatalf("search %+v %v", hits, err)
	}
	prompt := func(account, agent, query string) string {
		t.Helper()
		_, text, err := f.s.projectPrompt(ctx, account, job{Agent: agent, Request: submission{Messages: []input{{Role: "user", Content: query}}}})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for _, agent := range []string{mainbot, colleague.ID, ""} {
		if text := prompt(owner, agent, "Where is the dock key?"); !strings.Contains(text, "blue key") {
			t.Fatalf("prompt for %q missed the shared wiki", agent)
		}
	}
	if text := prompt("other", mainbot, "Where is the dock key?"); strings.Contains(text, "blue key") {
		t.Fatal("wiki leaked to another account")
	}
	isolated, err := wiki.Search(ctx, f.db, "other", "dock", 0, 5)
	if err != nil || len(isolated) != 0 {
		t.Fatalf("other search %+v %v", isolated, err)
	}
}

func TestBulkReplaceKeepsAnotherAgentsEntry(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := wiki.Put(ctx, tx, "acct", wiki.Entry{ID: "a", Agent: "agent_a", Content: "alpha", Version: 1, Position: 0}, true); err != nil {
			return err
		}
		return wiki.Put(ctx, tx, "acct", wiki.Entry{ID: "b", Agent: "agent_b", Content: "beta", Version: 1, Position: 1}, true)
	}); err != nil {
		t.Fatal(err)
	}
	err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		return replaceWikiText(ctx, tx, "acct", "agent_a", "alpha revised")
	})
	if err == nil || !strings.Contains(err.Error(), "another Agent") {
		t.Fatalf("stale replace: %v", err)
	}
	docs, err := wiki.List(ctx, db, "acct")
	if err != nil || wiki.Text(docs) != "alpha\n\nbeta" {
		t.Fatalf("entries changed: %q %v", wiki.Text(docs), err)
	}
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		return replaceWikiText(ctx, tx, "acct", "agent_a", "alpha revised\n\nbeta")
	}); err != nil {
		t.Fatal(err)
	}
	docs, err = wiki.List(ctx, db, "acct")
	if err != nil || wiki.Text(docs) != "alpha revised\n\nbeta" {
		t.Fatalf("kept replace: %q %v", wiki.Text(docs), err)
	}
	for _, doc := range docs {
		if doc.Content == "beta" && doc.ID != "b" {
			t.Fatalf("lost beta's identity: %+v", doc)
		}
	}
}

func TestUndoWholeTextKeepsAnotherAgentsEntry(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	profile := agentProfile{ID: "agent_a", Name: "A", Disabled: []string{}, Enabled: true, Revision: 1}
	if _, err = db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES('acct','agent_a',1,$1,true)", jsonString(profile)); err != nil {
		t.Fatal(err)
	}
	if err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := wiki.Put(ctx, tx, "acct", wiki.Entry{ID: "a", Agent: "agent_a", Content: "alpha", Version: 1, Position: 0}, true); err != nil {
			return err
		}
		if err := wiki.Put(ctx, tx, "acct", wiki.Entry{ID: "extra", Agent: "agent_a", Content: "extra", Version: 1, Position: 1}, true); err != nil {
			return err
		}
		return wiki.Put(ctx, tx, "acct", wiki.Entry{ID: "b", Agent: "agent_b", Content: "beta", Version: 1, Position: 2}, true)
	}); err != nil {
		t.Fatal(err)
	}
	current := "alpha\n\nextra\n\nbeta"
	change := obj{"id": "change_mem", "agentId": "agent_a", "path": "memory", "reason": "replace", "beforeContent": "alpha\n\nextra", "afterContent": current, "createdAt": 10, "revision": 1}
	if _, err = db.Exec("INSERT INTO harness_changes(owner,id,agent,revision,body) VALUES('acct','change_mem','agent_a',1,$1)", jsonString(change)); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db}
	if _, err = s.undoChange(ctx, "acct", "agent_a", "change_mem", obj{"revision": 1}); err == nil || !strings.Contains(err.Error(), "another Agent") {
		t.Fatalf("undo dropped or missed the other entry: %v", err)
	}
	docs, err := wiki.List(ctx, db, "acct")
	if err != nil || wiki.Text(docs) != current {
		t.Fatalf("undo changed the wiki: %q %v", wiki.Text(docs), err)
	}
	// The same undo is allowed when every removed paragraph belongs to this Agent.
	if _, err = db.Exec("DELETE FROM harness_wiki WHERE owner='acct' AND id='b'"); err != nil {
		t.Fatal(err)
	}
	own := "alpha\n\nextra"
	if _, err = db.Exec("UPDATE harness_changes SET body=$1 WHERE id='change_mem'", jsonString(obj{"id": "change_mem", "agentId": "agent_a", "path": "memory", "reason": "replace", "beforeContent": "alpha", "afterContent": own, "createdAt": 10, "revision": 1})); err != nil {
		t.Fatal(err)
	}
	if _, err = s.undoChange(ctx, "acct", "agent_a", "change_mem", obj{"revision": 1}); err != nil {
		t.Fatal(err)
	}
	docs, err = wiki.List(ctx, db, "acct")
	if err != nil || wiki.Text(docs) != "alpha" {
		t.Fatalf("own undo: %q %v", wiki.Text(docs), err)
	}
	for _, doc := range docs {
		if doc.Content == "alpha" && doc.ID != "a" {
			t.Fatalf("lost alpha's identity: %+v", doc)
		}
	}
}
