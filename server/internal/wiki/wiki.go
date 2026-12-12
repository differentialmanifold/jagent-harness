// Package wiki stores and ranks one account's shared documents in the harness SQL database.
package wiki

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	ID         string   `json:"id"`
	Agent      string   `json:"agentId"`
	Content    string   `json:"content"`
	Keywords   []string `json:"keywords"`
	Topic      string   `json:"topic"`
	Version    int64    `json:"version"`
	Path       string   `json:"path"`
	ReviewedAt int64    `json:"reviewedAt"`
}

const columns = "id,agent,content,keywords,topic,version,path,reviewed_at"

func scan(row interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	var keywords string
	err := row.Scan(&e.ID, &e.Agent, &e.Content, &keywords, &e.Topic, &e.Version, &e.Path, &e.ReviewedAt)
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
		out = append(out, e)
	}
	return out, rows.Err()
}
func List(ctx context.Context, db Reader, owner string) ([]Entry, error) {
	return entries(ctx, db, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 ORDER BY version,id", owner)
}

// MatchingSpan needs at most two files to distinguish a unique edit from
// an ambiguous one. SQL replace is literal and case-sensitive on both stores.
func MatchingSpan(ctx context.Context, db Reader, owner, old string) ([]Entry, error) {
	return entries(ctx, db, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 AND replace(content,$2,'')<>content LIMIT 2", owner, old)
}

func Page(ctx context.Context, db Reader, owner string, offset, limit int) ([]Entry, error) {
	return entries(ctx, db, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 ORDER BY version DESC,id LIMIT $2 OFFSET $3", owner, limit, offset)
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
		} else if unicode.IsLetter(r) || unicode.IsNumber(r) || word.Len() > 0 && (r == '+' || r == '#') {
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

// Use a reserved prefix for complete keywords so an exact phrase remains
// searchable even when it contains punctuation or only stop words.
func keywordTerm(text string) string {
	return "=" + strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func Delete(ctx context.Context, tx *sql.Tx, owner, id string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM harness_wiki_terms WHERE owner=$1 AND id=$2", owner, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM harness_wiki WHERE owner=$1 AND id=$2", owner, id)
	return err
}

// Put replaces the document and postings in the caller's revision-checked transaction.
func Put(ctx context.Context, tx *sql.Tx, owner string, e Entry) error {
	if !ValidPath(e.Path) || strings.TrimSpace(e.Content) == "" {
		return errors.New("wiki files require a relative Markdown path and content")
	}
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
	tokenize(strings.TrimSuffix(e.Path, ".md"), add)
	for _, k := range e.Keywords {
		freq[keywordTerm(k)] = 1
		tokenize(k, func(term string) { tags[term] = true; add(term); add(term) })
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO harness_wiki(owner,id,agent,path,content,keywords,topic,length,version,reviewed_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(owner,id) DO UPDATE SET agent=excluded.agent,path=excluded.path,content=excluded.content,keywords=excluded.keywords,topic=excluded.topic,length=excluded.length,version=excluded.version,reviewed_at=excluded.reviewed_at`, owner, e.ID, e.Agent, e.Path, e.Content, string(keywords), e.Topic, max(1, length), e.Version, e.ReviewedAt)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM harness_wiki_terms WHERE owner=$1 AND id=$2", owner, e.ID); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO harness_wiki_terms(owner,id,term,frequency,keyword) VALUES($1,$2,$3,$4,$5)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for term, n := range freq {
		if _, err = stmt.ExecContext(ctx, owner, e.ID, term, n, tags[term]); err != nil {
			return err
		}
	}
	return nil
}

var stop = strings.Fields("a an and are as at be by can could did do does for from had has have how i if in into is it its me my of on or our please should so some than that the their them then there these they this to us use using was we were what when where which who why will with would you your tell about help explain fact lesson preference 如何 什么 怎么 这个 可以 是否 需要 我们")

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
	wordCount := len(terms)
	if key := keywordTerm(query); len(key) > 1 && utf8.RuneCountInString(key) <= 65 {
		terms = append(terms, key)
	}
	if len(terms) == 0 || offset < 0 || limit <= 0 {
		return []Entry{}, nil
	}
	args := []any{owner}
	bindings := make([]string, len(terms))
	for i, term := range terms {
		args = append(args, term)
		bindings[i] = fmt.Sprintf("$%d", len(args))
	}
	// Rank postings against statistics from the same corpus snapshot.
	rows, err := db.QueryContext(ctx, `WITH corpus AS (SELECT COUNT(*) AS n,AVG(length) AS avglen FROM harness_wiki WHERE owner=$1),
 matches AS (SELECT id,term,frequency,keyword,COUNT(*) OVER(PARTITION BY term) AS df FROM harness_wiki_terms WHERE owner=$1 AND term IN (`+strings.Join(bindings, ",")+`))
 SELECT m.id,m.term,frequency,keyword,df,n,avglen,w.length,w.version FROM matches m JOIN harness_wiki w ON w.owner=$1 AND w.id=m.id CROSS JOIN corpus`, args...)
	if err != nil {
		return nil, err
	}
	type match struct {
		score, peak float64
		bestTerm    string
		version     int64
		count       int
		distinctive bool
		exact       bool
	}
	matches := map[string]*match{}
	for rows.Next() {
		var id, term string
		var tf, df, n, avg, length float64
		var keyword bool
		var version int64
		if err = rows.Scan(&id, &term, &tf, &keyword, &df, &n, &avg, &length, &version); err != nil {
			rows.Close()
			return nil, err
		}
		m := matches[id]
		if m == nil {
			m = &match{version: version}
			matches[id] = m
		}
		if strings.HasPrefix(term, "=") {
			m.exact = true
			continue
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
		if relevant && !m.exact && wordCount > 1 && m.count == 1 && !m.distinctive {
			continue
		}
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		if matches[a].exact != matches[b].exact {
			if matches[a].exact {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(matches[b].score, matches[a].score), strings.Compare(a, b))
	})
	out := []Entry{}
	if offset >= len(ids) {
		return out, nil
	}
	// Fetch a ranked page in one round trip. Skip any files whose versions
	// changed since scoring so stale postings cannot inject unrelated content.
	ids = ids[offset : offset+min(limit, len(ids)-offset)]
	best := matches[ids[0]]
	if relevant {
		for i, id := range ids {
			m := matches[id]
			if !m.exact && (best.exact || m.score < 0.25*best.score) {
				ids = ids[:i]
				break
			}
		}
	}
	args = []any{owner}
	bindings = make([]string, len(ids))
	for i, id := range ids {
		bindings[i] = fmt.Sprintf("$%d", i+2)
		args = append(args, id)
	}
	docs, err := entries(ctx, db, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 AND id IN ("+strings.Join(bindings, ",")+")", args...)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Entry, len(docs))
	for _, doc := range docs {
		byID[doc.ID] = doc
	}
	for _, id := range ids {
		e, ok := byID[id]
		if !ok || e.Version != matches[id].version {
			continue
		}
		if relevant {
			e.Content = excerpt(e.Content, matches[id].bestTerm, 400)
		}
		out = append(out, e)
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

// Wiki paths are account-relative. Reserving .md for files prevents a name from
// being both a file and a directory on either supported database.
func ValidPath(p string) bool {
	if !utf8.ValidString(p) || len(p) > 512 || !strings.HasSuffix(p, ".md") || strings.ContainsAny(p, "\\") || strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return false
	}
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if part == "" || part == "." || part == ".." || strings.TrimSpace(part) != part || part == ".md" || i < len(parts)-1 && strings.HasSuffix(part, ".md") {
			return false
		}
	}
	return true
}

type File struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

func Files(ctx context.Context, db Reader, owner string) ([]File, error) {
	rows, err := db.QueryContext(ctx, "SELECT id,path FROM harness_wiki WHERE owner=$1 ORDER BY path", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []File{}
	for rows.Next() {
		var f File
		if err = rows.Scan(&f.ID, &f.Path); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}
func Get(ctx context.Context, db Reader, owner, id string) (Entry, error) {
	return scan(db.QueryRowContext(ctx, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 AND id=$2", owner, id))
}
func ForReview(ctx context.Context, db Reader, owner string, cutoff int64) ([]Entry, error) {
	return entries(ctx, db, "SELECT "+columns+" FROM harness_wiki WHERE owner=$1 AND reviewed_at<$2 AND version<=$2 ORDER BY CASE WHEN reviewed_at=0 THEN 0 WHEN version>reviewed_at THEN 1 ELSE 2 END,reviewed_at,version,id LIMIT 6", owner, cutoff)
}
