// Package wiki stores and ranks one account's shared documents in the harness SQL database.
package wiki

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type Entry struct {
	ID       string   `json:"id"`
	Agent    string   `json:"agentId"`
	Content  string   `json:"content"`
	Keywords []string `json:"keywords"`
	Topic    string   `json:"topic"`
	Version  int64    `json:"version"`
	Position int64    `json:"-"`
}

const columns = "id,agent,content,keywords,topic,version,position"

func scan(row interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	var keywords string
	err := row.Scan(&e.ID, &e.Agent, &e.Content, &keywords, &e.Topic, &e.Version, &e.Position)
	if err == nil {
		err = json.Unmarshal([]byte(keywords), &e.Keywords)
	}
	return e, err
}
func entries(ctx context.Context, db Reader, query string, args ...any) ([]Entry, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(e.Content) == "" {
			continue
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
func List(ctx context.Context, db Reader, owner string) ([]Entry, error) {
	return entries(ctx, db, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 ORDER BY position,agent,id", owner)
}
func Page(ctx context.Context, db Reader, owner string, offset, limit int) ([]Entry, error) {
	return entries(ctx, db, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 ORDER BY position DESC,agent,id LIMIT $2 OFFSET $3", owner, limit, offset)
}
func Pending(ctx context.Context, db Reader, owner string, limit int, through int64) ([]Entry, error) {
	return entries(ctx, db, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 AND pending AND version<=$3 ORDER BY version,agent,id LIMIT $2", owner, limit, through)
}
func Text(docs []Entry) string {
	parts := make([]string, 0, len(docs))
	for _, e := range docs {
		if strings.TrimSpace(e.Content) == "" {
			continue
		}
		parts = append(parts, e.Content)
	}
	return strings.Join(parts, "\n\n")
}

// Visit lowercase words and overlapping CJK bigrams in document order.
func tokenize(text string, visit func(string)) {
	var word strings.Builder
	var prev rune
	var paired bool
	flush := func() {
		if word.Len() > 0 {
			if word.Len() <= 512 {
				visit(word.String())
			}
			word.Reset()
		}
		if prev != 0 && !paired {
			visit(string(prev))
		}
		prev = 0
		paired = false
	}
	for _, r := range text {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			if word.Len() > 0 {
				flush()
			}
			if prev != 0 {
				visit(string([]rune{prev, r}))
				paired = true
			}
			prev = r
		} else if unicode.IsLetter(r) || unicode.IsNumber(r) {
			if prev != 0 {
				flush()
			}
			word.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	flush()
}
func Delete(ctx context.Context, tx *sql.Tx, owner, agent, id string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM harness_wiki_terms WHERE owner=$1 AND agent=$2 AND id=$3", owner, agent, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM harness_wiki WHERE owner=$1 AND agent=$2 AND id=$3", owner, agent, id)
	return err
}

// Put replaces the document and postings in the caller's revision-checked transaction.
func Put(ctx context.Context, tx *sql.Tx, owner string, e Entry, pending bool) error {
	if e.Keywords == nil {
		e.Keywords = []string{}
	}
	keywords, err := json.Marshal(e.Keywords)
	if err != nil {
		return err
	}
	freq := map[string]int{}
	tags := map[string]bool{}
	length := 0
	add := func(term string) { freq[term]++; length++ }
	tokenize(e.Content, add)
	tokenize(e.Topic, add)
	for _, k := range e.Keywords {
		tokenize(k, func(term string) { tags[term] = true; add(term); add(term) })
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO harness_wiki(owner,agent,id,position,content,keywords,topic,length,version,pending)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(owner,agent,id) DO UPDATE SET position=excluded.position,content=excluded.content,keywords=excluded.keywords,topic=excluded.topic,length=excluded.length,version=excluded.version,pending=excluded.pending`, owner, e.Agent, e.ID, e.Position, e.Content, string(keywords), e.Topic, length, e.Version, pending)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM harness_wiki_terms WHERE owner=$1 AND agent=$2 AND id=$3", owner, e.Agent, e.ID); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO harness_wiki_terms(owner,agent,id,term,frequency,keyword) VALUES($1,$2,$3,$4,$5,$6)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for term, n := range freq {
		if _, err = stmt.ExecContext(ctx, owner, e.Agent, e.ID, term, n, tags[term]); err != nil {
			return err
		}
	}
	return nil
}

var stop = strings.Fields("a an and are as at be by can could did do does for from had has have how i if in into is it its me my of on or our please should so some than that the their them then there these they this to us use using was we were what when where which who why will with would you your tell about help explain fact lesson preference")

func Search(ctx context.Context, db Reader, owner, query string, offset, limit int) ([]Entry, error) {
	return search(ctx, db, owner, query, offset, limit, false)
}
func Relevant(ctx context.Context, db Reader, owner, query string) ([]Entry, error) {
	return search(ctx, db, owner, query, 0, 4, true)
}
func search(ctx context.Context, db Reader, owner, query string, offset, limit int, relevant bool) ([]Entry, error) {
	terms := []string{}
	tokenize(query, func(term string) {
		if len(terms) < 48 && !slices.Contains(stop, term) && !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	})
	if len(terms) == 0 {
		return []Entry{}, nil
	}
	args := []any{owner}
	bindings := make([]string, len(terms))
	for i, term := range terms {
		args = append(args, term)
		bindings[i] = fmt.Sprintf("$%d", len(args))
	}
	// Rank postings against statistics from the account's shared corpus.
	rows, err := db.QueryContext(ctx, `WITH corpus AS (SELECT COUNT(*) AS n,AVG(length) AS avglen FROM harness_wiki WHERE owner=$1),
 matches AS (SELECT agent,id,term,frequency,keyword,COUNT(*) OVER(PARTITION BY term) AS df FROM harness_wiki_terms WHERE owner=$1 AND term IN (`+strings.Join(bindings, ",")+`))
 SELECT m.agent,m.id,m.term,frequency,keyword,df,n,avglen,w.length,w.version FROM matches m JOIN harness_wiki w ON w.owner=$1 AND w.agent=m.agent AND w.id=m.id CROSS JOIN corpus`, args...)
	if err != nil {
		return nil, err
	}
	type match struct {
		score, peak float64
		bestTerm    string
		version     int64
		count       int
		distinctive bool
	}
	matches := map[string]*match{}
	for rows.Next() {
		var agent, id, term string
		var tf, df, n, avg, length float64
		var keyword bool
		var version int64
		if err = rows.Scan(&agent, &id, &term, &tf, &keyword, &df, &n, &avg, &length, &version); err != nil {
			rows.Close()
			return nil, err
		}
		key := agent + "\x00" + id
		m := matches[key]
		if m == nil {
			m = &match{version: version}
			matches[key] = m
		}
		contribution := math.Log1p((n-df+0.5)/(df+0.5)) * tf * 2.2 / (tf + 1.2*(0.25+0.75*length/avg))
		m.score += contribution
		m.count++
		m.distinctive = m.distinctive || keyword || df/n <= 0.15
		if contribution > m.peak || contribution == m.peak && term < m.bestTerm {
			m.peak = contribution
			m.bestTerm = term
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(matches))
	for id, m := range matches {
		if relevant && len(terms) > 1 && m.count == 1 && !m.distinctive {
			continue
		}
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(matches[b].score, matches[a].score), strings.Compare(a, b))
	})
	out := []Entry{}
	if offset >= len(ids) || limit <= 0 {
		return out, nil
	}
	// The browser exposes all lexical matches. Automatic injection also requires
	// support from multiple question terms or an explicit keyword for partial hits.
	for _, key := range ids[offset:] {
		if relevant && matches[key].score < 0.25*matches[ids[0]].score {
			break
		}
		agent, id, _ := strings.Cut(key, "\x00")
		e, err := scan(db.QueryRowContext(ctx, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 AND agent=$2 AND id=$3 AND version=$4", owner, agent, id, matches[key].version))
		if err == sql.ErrNoRows || err == nil && strings.TrimSpace(e.Content) == "" {
			continue
		}
		if err != nil {
			return nil, err
		}
		if relevant {
			e.Content = excerpt(e.Content, matches[key].bestTerm, 400)
		}
		out = append(out, e)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// Center long excerpts on the strongest matching term when it occurs in the body.
func excerpt(content, term string, limit int) string {
	runes := []rune(content)
	if len(runes) <= limit {
		return content
	}
	lower := strings.ToLower(content)
	start := 0
	if i := strings.Index(lower, term); i >= 0 {
		start = max(0, min(len(runes)-limit, utf8.RuneCountInString(lower[:i])-limit/3))
	}
	end := start + limit
	text := string(runes[start:end])
	if start > 0 {
		text = "…" + text
	}
	if end < len(runes) {
		text += "…"
	}
	return text
}
