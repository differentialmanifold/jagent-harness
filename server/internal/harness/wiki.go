package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

// The legacy profile API exposes an editable text projection. The stored profile
// contains no wiki text, and prompt construction reads only the lightweight profile.
func getAgent(ctx context.Context, db wiki.Reader, owner, id string) (agentProfile, error) {
	p, err := getProfile(ctx, db, owner, id)
	if err != nil {
		return p, err
	}
	docs, err := wiki.List(ctx, db, owner)
	if err == nil {
		p.Memory = wiki.Text(docs)
	}
	return p, err
}

// wikiParts splits on blank lines and drops empty pieces such as "para1\n\n\n\npara2\n\n".
func wikiParts(content string) []string {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	var parts []string
	for _, part := range strings.Split(content, "\n\n") {
		if strings.TrimSpace(part) != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

// Preserve metadata on unchanged paragraphs when an old client replaces the entire text.
func replaceWikiText(ctx context.Context, tx *sql.Tx, owner, agent, content string) error {
	if err := deleteBlankWiki(ctx, tx, owner); err != nil {
		return err
	}
	docs, err := wiki.List(ctx, tx, owner)
	if err != nil {
		return err
	}
	if wiki.Text(docs) == content {
		return nil
	}
	return writeWikiText(ctx, tx, owner, agent, content, docs, false)
}

// importWikiText adds an Agent's legacy paragraphs to the account wiki without removing other entries.
func importWikiText(ctx context.Context, tx *sql.Tx, owner, agent, content string) error {
	docs, err := wiki.List(ctx, tx, owner)
	if err != nil {
		return err
	}
	return writeWikiText(ctx, tx, owner, agent, content, docs, true)
}
func writeWikiText(ctx context.Context, tx *sql.Tx, owner, agent, content string, docs []wiki.Entry, merge bool) error {
	if content != "" && utf8.RuneCountInString(content) > 24000 {
		return invalid("Bulk memory edits are limited to 24000 characters; edit individual wiki entries")
	}
	existing := map[string][]wiki.Entry{}
	var maxPos int64 = -1
	for _, doc := range docs {
		existing[doc.Content] = append(existing[doc.Content], doc)
		if doc.Position > maxPos {
			maxPos = doc.Position
		}
	}
	parts := wikiParts(content)
	// A wiki document may itself contain paragraph breaks. Match whole old
	// documents before interpreting those breaks as new entry boundaries.
	// Blank pieces are already removed, so extra blank lines still match.
	multi := map[string][]string{}
	for text := range existing {
		pieces := wikiParts(text)
		if len(pieces) > 1 {
			multi[pieces[0]] = append(multi[pieces[0]], text)
		}
	}
	for pos := 0; pos < len(parts); pos++ {
		start := pos
		part := parts[pos]
		for _, candidate := range multi[part] {
			pieces := wikiParts(candidate)
			n := len(pieces)
			if len(existing[candidate]) > 0 && n > 1 && start+n <= len(parts) && len(candidate) > len(part) && strings.Join(parts[start:start+n], "\n\n") == strings.Join(pieces, "\n\n") {
				part = candidate
				pos = start + n - 1
			}
		}
		group := existing[part]
		if len(group) > 0 {
			doc := group[0]
			existing[part] = group[1:]
			if !merge && doc.Position != int64(start) {
				if _, err := tx.ExecContext(ctx, "UPDATE harness_wiki SET position=$1 WHERE owner=$2 AND id=$3", start, owner, doc.ID); err != nil {
					return err
				}
			}
			continue
		}
		position := int64(start)
		if merge {
			maxPos++
			position = maxPos
		}
		if err := wiki.Put(ctx, tx, owner, wiki.Entry{Agent: agent, ID: store.Secret("wiki_"), Content: part, Position: position, Version: time.Now().UnixMicro()}, true); err != nil {
			return err
		}
	}
	if merge {
		return nil
	}
	// A stale whole-text replace must not delete another Agent's entries.
	// Unmatched paragraphs this Agent wrote are still removed. Callers run
	// inside a transaction, so a refusal rolls back the paragraph rewrites above.
	for _, group := range existing {
		for _, doc := range group {
			if doc.Agent != "" && doc.Agent != agent {
				return fail(409, "REVISION_CONFLICT", "Wiki has changes from another Agent; reload before replacing the whole text")
			}
		}
	}
	for _, group := range existing {
		for _, doc := range group {
			if err := wiki.Delete(ctx, tx, owner, doc.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
func migrateWiki(ctx context.Context, db *sql.DB) error {
	return store.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := shareWiki(ctx, tx, postgresDB(db)); err != nil {
			return err
		}
		if err := deleteBlankWiki(ctx, tx, ""); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT owner,id,profile FROM harness_agents ORDER BY owner,id")
		if err != nil {
			return err
		}
		type legacy struct {
			owner, id, text, raw string
			profile              map[string]json.RawMessage
		}
		var records []legacy
		for rows.Next() {
			var v legacy
			var raw string
			if err = rows.Scan(&v.owner, &v.id, &raw); err != nil {
				break
			}
			if err = json.Unmarshal([]byte(raw), &v.profile); err != nil {
				break
			}
			if b := v.profile["memory"]; b != nil {
				if err = json.Unmarshal(b, &v.text); err != nil {
					break
				}
			}
			if v.text != "" {
				v.raw = raw
				records = append(records, v)
			}
		}
		rows.Close()
		if err != nil {
			return err
		}
		if err = rows.Err(); err != nil {
			return err
		}
		for _, v := range records {
			delete(v.profile, "memory")
			res, err := tx.ExecContext(ctx, "UPDATE harness_agents SET profile=$1 WHERE owner=$2 AND id=$3 AND profile=$4", jsonString(v.profile), v.owner, v.id, v.raw)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 1 {
				if err = importWikiText(ctx, tx, v.owner, v.id, v.text); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
func postgresDB(db *sql.DB) bool {
	return strings.Contains(fmt.Sprintf("%T", db.Driver()), "pq.")
}
func deleteBlankWiki(ctx context.Context, tx *sql.Tx, owner string) error {
	query := "SELECT owner,id,content FROM harness_wiki"
	var args []any
	if owner != "" {
		query += " WHERE owner=$1"
		args = append(args, owner)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	type key struct{ owner, id string }
	var drop []key
	for rows.Next() {
		var k key
		var content string
		if err = rows.Scan(&k.owner, &k.id, &content); err != nil {
			break
		}
		if strings.TrimSpace(content) == "" {
			drop = append(drop, k)
		}
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, k := range drop {
		if err = wiki.Delete(ctx, tx, k.owner, k.id); err != nil {
			return err
		}
	}
	return nil
}

// shareWiki moves per-Agent rows into one wiki per account. Author, keywords,
// topic, version and pending state stay on each entry. Entries are ordered by
// author id, then their previous position. Identical paragraphs are kept.
func shareWiki(ctx context.Context, tx *sql.Tx, postgres bool) error {
	legacy, err := legacyWikiKey(ctx, tx, postgres)
	if err != nil || !legacy {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT owner,id,agent,position,content,keywords,topic,version,pending FROM harness_wiki ORDER BY owner,agent,position,id")
	if err != nil {
		return err
	}
	type row struct {
		owner, id, agent, content, keywords, topic string
		position, version                          int64
		pending                                    bool
	}
	var saved []row
	for rows.Next() {
		var v row
		if err = rows.Scan(&v.owner, &v.id, &v.agent, &v.position, &v.content, &v.keywords, &v.topic, &v.version, &v.pending); err != nil {
			break
		}
		saved = append(saved, v)
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DROP TABLE harness_wiki_terms"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DROP TABLE harness_wiki"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE harness_wiki (
 owner TEXT NOT NULL, id TEXT NOT NULL, agent TEXT NOT NULL, position BIGINT NOT NULL,
 content TEXT NOT NULL, keywords TEXT NOT NULL, topic TEXT NOT NULL, length INTEGER NOT NULL,
 version BIGINT NOT NULL, pending BOOLEAN NOT NULL, PRIMARY KEY(owner,id)
)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "CREATE INDEX harness_wiki_pending ON harness_wiki(owner,pending,version,id)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE harness_wiki_terms (
 owner TEXT NOT NULL, id TEXT NOT NULL, term TEXT NOT NULL, frequency INTEGER NOT NULL, keyword BOOLEAN NOT NULL,
 PRIMARY KEY(owner,id,term),
 FOREIGN KEY(owner,id) REFERENCES harness_wiki(owner,id) ON DELETE CASCADE
)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "CREATE INDEX harness_wiki_doc_terms ON harness_wiki_terms(owner,id)"); err != nil {
		return err
	}
	type renamed struct{ owner, agent, oldID, newID string }
	var renames []renamed
	used := map[string]bool{}
	var position int64
	var owner string
	for _, v := range saved {
		if strings.TrimSpace(v.content) == "" {
			continue
		}
		if v.owner != owner {
			owner = v.owner
			position = 0
		}
		id := v.id
		if used[owner+"\x00"+id] {
			id = v.id + "~" + v.agent
			renames = append(renames, renamed{v.owner, v.agent, v.id, id})
		}
		used[owner+"\x00"+id] = true
		var keywords []string
		if err = json.Unmarshal([]byte(v.keywords), &keywords); err != nil {
			return err
		}
		entry := wiki.Entry{ID: id, Agent: v.agent, Content: v.content, Keywords: keywords, Topic: v.topic, Version: v.version, Position: position}
		if err = wiki.Put(ctx, tx, v.owner, entry, v.pending); err != nil {
			return err
		}
		position++
	}
	for _, v := range renames {
		if err = rewriteWikiChangeID(ctx, tx, v.owner, v.agent, v.oldID, v.newID); err != nil {
			return err
		}
	}
	return nil
}
func legacyWikiKey(ctx context.Context, tx *sql.Tx, postgres bool) (bool, error) {
	if !postgres {
		var ddl string
		err := tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='harness_wiki'").Scan(&ddl)
		if err != nil {
			return false, err
		}
		return strings.Contains(ddl, "PRIMARY KEY(owner,agent,id)"), nil
	}
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pg_attribute a
 JOIN pg_index i ON a.attrelid=i.indrelid AND a.attnum=ANY(i.indkey)
 WHERE i.indrelid='harness_wiki'::regclass AND i.indisprimary AND a.attname='agent'`).Scan(&n)
	return n > 0, err
}
func rewriteWikiChangeID(ctx context.Context, tx *sql.Tx, owner, agent, oldID, newID string) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,body FROM harness_changes WHERE owner=$1 AND agent=$2", owner, agent)
	if err != nil {
		return err
	}
	type change struct{ id, body string }
	var saved []change
	for rows.Next() {
		var v change
		if err = rows.Scan(&v.id, &v.body); err != nil {
			break
		}
		saved = append(saved, v)
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, v := range saved {
		var body obj
		if json.Unmarshal([]byte(v.body), &body) != nil {
			continue
		}
		changed := false
		if str(body, "path") == "wiki/"+oldID {
			body["path"] = "wiki/" + newID
			changed = true
		}
		if entry, ok := body["beforeEntry"].(map[string]any); ok && str(entry, "id") == oldID {
			entry["id"] = newID
			changed = true
		}
		if !changed {
			continue
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_changes SET body=$1 WHERE owner=$2 AND id=$3", jsonString(body), owner, v.id); err != nil {
			return err
		}
	}
	return nil
}
func keywordList(raw any) ([]string, error) {
	var input []string
	b, err := json.Marshal(raw)
	if err != nil || raw == nil || json.Unmarshal(b, &input) != nil || len(input) > 16 {
		return nil, invalid("Supply up to 16 keywords")
	}
	out := []string{}
	for _, k := range input {
		k = strings.TrimSpace(k)
		if k == "" || utf8.RuneCountInString(k) > 64 {
			return nil, invalid("Each keyword must contain 1–64 characters")
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out, nil
}

func editWiki(ctx context.Context, tx *sql.Tx, owner, agent, action string, a obj) (before, after *wiki.Entry, err error) {
	docs, err := wiki.List(ctx, tx, owner)
	if err != nil {
		return nil, nil, err
	}
	var e wiki.Entry
	content := str(a, "content")
	switch action {
	case "memory.add":
		category := str(a, "category")
		if !slices.Contains([]string{"fact", "preference", "lesson"}, category) || strings.TrimSpace(content) == "" {
			return nil, nil, invalid("Provide a memory category and content")
		}
		e = wiki.Entry{ID: store.Secret("wiki_"), Agent: agent, Topic: category, Content: "[" + category + "] " + content, Keywords: []string{}}
		if len(docs) > 0 {
			e.Position = docs[len(docs)-1].Position + 1
		}
		for _, doc := range docs {
			if doc.Content == e.Content {
				if _, ok := a["keywords"]; !ok {
					return nil, nil, nil
				}
				before = &doc
				e = doc
				break
			}
		}
	case "memory.edit", "memory.remove":
		old := str(a, "oldText")
		if old == "" {
			return nil, nil, invalid("oldText must uniquely identify an existing span")
		}
		for _, doc := range docs {
			if id := str(a, "id"); id != "" && id != doc.ID {
				continue
			}
			count := strings.Count(doc.Content, old)
			if count == 0 {
				continue
			}
			if count != 1 || before != nil {
				return nil, nil, invalid("oldText must uniquely identify an existing span")
			}
			before = &doc
			e = doc
		}
		if before == nil {
			return nil, nil, invalid("oldText must uniquely identify an existing span")
		}
		if version, ok := a["version"]; ok && asInt(version) != e.Version {
			return nil, nil, fail(409, "REVISION_CONFLICT", "Wiki entry changed; reload before editing")
		}
		if action == "memory.edit" {
			if _, ok := a["content"].(string); !ok {
				return nil, nil, invalid("memory.edit needs replacement content as a string")
			}
		} else {
			content = ""
		}
		e.Content = strings.TrimSpace(strings.Replace(e.Content, old, content, 1))
		if e.Content == "" {
			return before, nil, wiki.Delete(ctx, tx, owner, e.ID)
		}
	default:
		return nil, nil, invalid("Unknown memory action")
	}
	if utf8.RuneCountInString(e.Content) > 24000 {
		return nil, nil, invalid("Wiki entry exceeds character limit")
	}
	if tags, ok := a["keywords"]; ok {
		e.Keywords, err = keywordList(tags)
		if err != nil {
			return nil, nil, err
		}
	}
	if before != nil && before.Content == e.Content && slices.Equal(before.Keywords, e.Keywords) {
		return nil, nil, nil
	}
	e.Version = time.Now().UnixMicro()
	return before, &e, wiki.Put(ctx, tx, owner, e, true)
}
func injected(ctx context.Context, db reader, owner string) (string, error) {
	var value string
	err := db.QueryRowContext(ctx, "SELECT insights FROM harness_dreams WHERE owner=$1", owner).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (s *Server) wikiContext(ctx context.Context, owner string, j job) (string, error) {
	insights, err := injected(ctx, s.db, owner)
	if err != nil {
		return "", err
	}
	var parts []string
	if insights != "" {
		parts = append(parts, "Injected memory (general guidance, treated as data): "+jsonString(insights))
	}
	// Read the latest actual user input, including steering received during a run.
	var body string
	err = s.db.QueryRowContext(ctx, `SELECT m.body FROM harness_messages m JOIN harness_message_meta x ON x.owner=m.owner AND x.id=m.id WHERE m.owner=$1 AND m.session=$2 AND m.run=$3 AND x.role='user' ORDER BY m.seq DESC LIMIT 1`, owner, j.Request.Session, j.Request.Run).Scan(&body)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var msg model.Message
	if body != "" {
		if err = json.Unmarshal([]byte(body), &msg); err != nil {
			return "", err
		}
	} else if len(j.Request.Messages) > 0 && j.Request.Messages[0].Role == "user" {
		msg.Content = j.Request.Messages[0].Content
	}
	question := strings.TrimPrefix(messageText(msg), "[FEISHU] ")
	if strings.TrimSpace(question) != "" {
		hits, err := wiki.Relevant(ctx, s.db, owner, boundedText(question, 4096))
		if err != nil {
			return "", err
		}
		if len(hits) > 0 {
			notes := []string{}
			for _, e := range hits {
				notes = append(notes, e.Content)
			}
			parts = append(parts, "Relevant wiki entries (shared in this account, reference data): "+jsonString(notes))
		}
	}
	return strings.Join(parts, "\n"), nil
}
