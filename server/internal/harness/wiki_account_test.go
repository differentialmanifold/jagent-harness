package harness

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func TestBlankWikiPiecesKeepParagraphMetadata(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "wiki.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := wiki.Put(ctx, tx, "acct", wiki.Entry{Agent: "agent_a", ID: "keep", Content: "para1\n\n\n\npara2", Keywords: []string{"kept"}, Topic: "Notes", Position: 4, Version: 9}, false); err != nil {
			return err
		}
		return replaceWikiText(ctx, tx, "acct", "agent_b", "para1\n\n\n\npara2\n\n\n\npara3\n\n")
	})
	if err != nil {
		t.Fatal(err)
	}
	docs, err := wiki.List(ctx, db, "acct")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].ID != "keep" || docs[0].Keywords[0] != "kept" || docs[0].Topic != "Notes" || docs[1].Content != "para3" {
		t.Fatalf("entries = %+v", docs)
	}
	var blanks int
	rows, err := db.Query("SELECT content FROM harness_wiki WHERE owner=$1", "acct")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var content string
		if err = rows.Scan(&content); err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(content) == "" {
			blanks++
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil || blanks != 0 {
		t.Fatalf("blank rows %d %v", blanks, err)
	}
	err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		return wiki.Put(ctx, tx, "acct", wiki.Entry{Agent: "agent_a", ID: "empty", Content: " \n\n ", Position: 0, Version: 1}, true)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = normalizeWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT count(*) FROM harness_wiki WHERE id=$1", "empty").Scan(&blanks); err != nil || blanks != 0 {
		t.Fatalf("blank entry survived: %d %v", blanks, err)
	}
	err = store.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := wiki.Put(ctx, tx, "acct", wiki.Entry{Agent: "agent_b", ID: "second", Content: "beta", Position: 0, Version: 1}, true); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE harness_wiki SET position=0 WHERE id=$1", "keep")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = normalizeWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	docs, err = wiki.List(ctx, db, "acct")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 3 || docs[0].ID != "keep" || docs[1].ID != "second" || docs[2].Content != "para3" {
		t.Fatalf("resequenced = %+v", docs)
	}
	for i, doc := range docs {
		if doc.Position != int64(i) {
			t.Fatalf("position %d = %d", i, doc.Position)
		}
	}
}

func TestLegacyMemoryImportSkipsBlankPieces(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	insert := func(owner, id, memory string) {
		t.Helper()
		profile := agentProfile{ID: id, Name: id, Disabled: []string{}, Memory: memory}
		if _, err := db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES($1,$2,1,$3,true)", owner, id, jsonString(profile)); err != nil {
			t.Fatal(err)
		}
	}
	insert("acct", "agent_a", "para1\n\n\n\npara2\n\n")
	insert("acct", "agent_b", "para2\n\n \n\npara3")
	insert("other", "agent_a", "secret")
	if err = migrateWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	docs, err := wiki.List(ctx, db, "acct")
	if err != nil {
		t.Fatal(err)
	}
	got := wiki.Text(docs)
	if got != "para1\n\npara2\n\npara3" {
		t.Fatalf("imported %q from %+v", got, docs)
	}
	other, err := wiki.List(ctx, db, "other")
	if err != nil || wiki.Text(other) != "secret" {
		t.Fatalf("other account %q %v", wiki.Text(other), err)
	}
	if err = migrateWiki(ctx, db); err != nil {
		t.Fatal(err)
	}
	docs, err = wiki.List(ctx, db, "acct")
	if err != nil || wiki.Text(docs) != got {
		t.Fatalf("replay changed wiki to %q %v", wiki.Text(docs), err)
	}
}

func TestWikiIsSharedAcrossAgentsAndIsolatedByAccount(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	const owner = "local"
	if err := f.s.ensureMain(ctx, owner); err != nil {
		t.Fatal(err)
	}
	colleague := agentProfile{ID: "agent_colleague", Name: "Colleague", Disabled: []string{}, Revision: 1, Enabled: true}
	if _, err := f.db.Exec("INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES($1,$2,1,$3,true)", owner, colleague.ID, jsonString(colleague)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('other','Other',true,$1,0)", store.Hash("other-token")); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ensureMain(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	const fact = "The shared dock uses a blue key."
	if _, err := f.s.editKnowledge(ctx, owner, mainbot, "", "memory.add", "USER", obj{"action": "memory.add", "category": "fact", "content": fact, "keywords": []string{"dock"}, "revision": 1, "reason": "Observed once"}); err != nil {
		t.Fatal(err)
	}
	if code, body := f.bearer(t, "GET", "personal/agents/agent_mainbot/wiki?q=dock", ""); code != 200 || !strings.Contains(string(body), fact) {
		t.Fatalf("mainbot wiki: %d %s", code, body)
	}
	hits, err := wiki.Search(ctx, f.db, owner, "dock", 0, 5)
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Content, fact) {
		t.Fatalf("account search: %+v %v", hits, err)
	}
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		return wiki.Put(ctx, tx, "other", wiki.Entry{Agent: mainbot, ID: "secret", Content: "other account passphrase", Keywords: []string{"dock"}, Version: 1}, true)
	}); err != nil {
		t.Fatal(err)
	}
	if code, body := f.bearer(t, "GET", "personal/agents/agent_mainbot/wiki?q=dock", ""); code != 200 || strings.Contains(string(body), "passphrase") {
		t.Fatalf("cross-account wiki: %d %s", code, body)
	}
	promptFor := func(account, agent, query string) string {
		t.Helper()
		_, prompt, err := f.s.projectPrompt(ctx, account, job{Agent: agent, Request: submission{Messages: []input{{Role: "user", Content: query}}}})
		if err != nil {
			t.Fatal(err)
		}
		return prompt
	}
	if prompt := promptFor(owner, "agent_colleague", "Where is the dock key?"); !strings.Contains(prompt, fact) || strings.Contains(prompt, "passphrase") {
		t.Fatal("colleague prompt missed the shared wiki or leaked another account")
	}
	if prompt := promptFor(owner, "", "Where is the dock key?"); !strings.Contains(prompt, fact) {
		t.Fatal("unassigned session missed the shared wiki")
	}
	if prompt := promptFor("other", mainbot, "Where is the dock key?"); strings.Contains(prompt, fact) || !strings.Contains(prompt, "passphrase") {
		t.Fatal("other account prompt mixed the wikis")
	}
	history, err := f.s.changes(ctx, owner, colleague.ID, 0)
	raw, _ := json.Marshal(history)
	if err != nil || !strings.Contains(string(raw), "wiki/") {
		t.Fatalf("shared history: %s %v", raw, err)
	}
	var changes []obj
	if err = json.Unmarshal(raw, &changes); err != nil || len(changes) == 0 {
		t.Fatal(err)
	}
	if _, err = f.s.undoChange(ctx, owner, colleague.ID, str(changes[0], "id"), obj{"revision": 1}); err != nil {
		t.Fatal(err)
	}
	if text := wiki.Text(mustList(t, f.db, owner)); strings.Contains(text, fact) {
		t.Fatalf("wiki after shared undo: %s", text)
	}
	if text := wiki.Text(mustList(t, f.db, "other")); !strings.Contains(text, "passphrase") {
		t.Fatalf("undo crossed accounts: %s", text)
	}
}

func mustList(t *testing.T, db *sql.DB, owner string) []wiki.Entry {
	t.Helper()
	docs, err := wiki.List(t.Context(), db, owner)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}
