package wiki_test

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func TestBM25Index(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	put := func(owner, agent, id, content string, keywords ...string) {
		t.Helper()
		err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
			return wiki.Put(ctx, tx, owner, wiki.Entry{Agent: agent, ID: id, Path: id + ".md", Content: content, Keywords: keywords, Version: 1})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	put("owner", "a", "short", "rollout rollout", "nightly", "回滚策略")
	put("owner", "a", "long", "rollout "+strings.Repeat("details ", 100))
	put("owner", "b", "from-b", "rollout")
	put("other", "a", "private", "rollout")
	hits, err := wiki.Search(ctx, db, "owner", "ROLLOUT rollout", 0, 4)
	if err != nil || len(hits) != 3 || hits[0].ID != "short" {
		t.Fatalf("BM25 hits %v, error %v", hits, err)
	}
	sawB := false
	for _, hit := range hits {
		if hit.ID == "private" {
			t.Fatal("other account leaked into search")
		}
		if hit.ID == "from-b" {
			sawB = true
		}
	}
	if !sawB {
		t.Fatal("same-account entry from another agent was hidden")
	}
	for _, q := range []string{"nightly", "回滚"} {
		hits, err = wiki.Relevant(ctx, db, "owner", q)
		if err != nil || len(hits) != 1 || hits[0].ID != "short" {
			t.Fatalf("%q: %+v, %v", q, hits, err)
		}
	}
	for _, q := range []string{"the and is", "astronomy", "details of Jupiter"} {
		hits, err = wiki.Relevant(ctx, db, "owner", q)
		if err != nil || len(hits) != 0 {
			t.Fatalf("unrelated query %q: %+v, %v", q, hits, err)
		}
	}
	other, err := wiki.Search(ctx, db, "other", "rollout", 0, 5)
	if err != nil || len(other) != 1 || other[0].ID != "private" {
		t.Fatalf("other account: %+v %v", other, err)
	}
	put("owner", "a", "short", strings.Repeat("setup ", 160)+"galaxy coordinates")
	hits, err = wiki.Relevant(ctx, db, "owner", "galaxy coordinates")
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Content, "galaxy coordinates") {
		t.Fatalf("missing matching passage: %v %v", hits, err)
	}
	hits, err = wiki.Search(ctx, db, "owner", "nightly", 0, 5)
	if err != nil || len(hits) != 0 {
		t.Fatalf("stale postings: %v %v", hits, err)
	}
}

func TestLiteralKeywordsAndRanking(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, file := range []wiki.Entry{
		{ID: "one", Path: "Atlas/library.md", Content: strings.Repeat("long reference ", 100), Keywords: []string{"C++", "Blue Harbor", "IT", "部署策略"}},
		{ID: "two", Path: "Boreal/build.md", Content: "Blue harbor harbor blue.", Keywords: []string{"C#"}},
	} {
		if err := store.Transaction(ctx, db, func(tx *sql.Tx) error { return wiki.Put(ctx, tx, "u", file) }); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]string{"C++": "one", "C#": "two", "  BLUE   Harbor ": "one", "IT": "one", "部署策略": "one"} {
		found, err := wiki.Relevant(ctx, db, "u", query)
		if err != nil || len(found) != 1 || found[0].ID != want {
			t.Errorf("query %q, found %v: %v", query, found, err)
		}
	}
	for page, want := range []string{"one", "two"} {
		found, err := wiki.Search(ctx, db, "u", "Blue Harbor", page, 1)
		if err != nil || len(found) != 1 || found[0].ID != want {
			t.Errorf("page %d, found %v: %v", page, found, err)
		}
	}
}
