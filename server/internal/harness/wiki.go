package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

func lockWiki(ctx context.Context, tx *sql.Tx, owner string) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO harness_wiki_lock(owner) VALUES($1) ON CONFLICT DO NOTHING", owner); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE harness_wiki_lock SET owner=owner WHERE owner=$1", owner)
	return err
}

func deleteBlankWiki(ctx context.Context, tx *sql.Tx, owner string) error {
	query := "SELECT owner,agent,id,content FROM harness_wiki"
	var args []any
	if owner != "" {
		query += " WHERE owner=$1"
		args = append(args, owner)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	type blank struct{ owner, agent, id string }
	var drop []blank
	for rows.Next() {
		var v blank
		var content string
		if err = rows.Scan(&v.owner, &v.agent, &v.id, &content); err != nil {
			rows.Close()
			return err
		}
		if strings.TrimSpace(content) == "" {
			drop = append(drop, v)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, v := range drop {
		if err = wiki.Delete(ctx, tx, v.owner, v.agent, v.id); err != nil {
			return err
		}
	}
	return nil
}

// Give every entry of an account a unique position when older per-Agent rows overlap.
// Order is agent id, then the previous position, then id. Unique positions are left alone.
func resequenceCollidingWiki(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT owner FROM harness_wiki GROUP BY owner, position HAVING COUNT(*)>1")
	if err != nil {
		return err
	}
	owners := []string{}
	seen := map[string]bool{}
	for rows.Next() {
		var owner string
		if err = rows.Scan(&owner); err != nil {
			rows.Close()
			return err
		}
		if !seen[owner] {
			seen[owner] = true
			owners = append(owners, owner)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, owner := range owners {
		entries, err := tx.QueryContext(ctx, "SELECT agent,id,position FROM harness_wiki WHERE owner=$1 ORDER BY agent,position,id", owner)
		if err != nil {
			return err
		}
		type row struct {
			agent, id string
			position  int64
		}
		var docs []row
		for entries.Next() {
			var v row
			if err = entries.Scan(&v.agent, &v.id, &v.position); err != nil {
				entries.Close()
				return err
			}
			docs = append(docs, v)
		}
		entries.Close()
		if err = entries.Err(); err != nil {
			return err
		}
		for i, v := range docs {
			if v.position == int64(i) {
				continue
			}
			if _, err = tx.ExecContext(ctx, "UPDATE harness_wiki SET position=$1 WHERE owner=$2 AND agent=$3 AND id=$4", i, owner, v.agent, v.id); err != nil {
				return err
			}
		}
	}
	return nil
}

func normalizeWiki(ctx context.Context, db *sql.DB) error {
	return store.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := deleteBlankWiki(ctx, tx, ""); err != nil {
			return err
		}
		return resequenceCollidingWiki(ctx, tx)
	})
}

// Preserve metadata on unchanged paragraphs when an old client replaces the entire text.
func replaceWikiText(ctx context.Context, tx *sql.Tx, owner, agent, content string) error {
	if err := lockWiki(ctx, tx, owner); err != nil {
		return err
	}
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
	existing := map[string][]wiki.Entry{}
	for _, doc := range docs {
		existing[doc.Content] = append(existing[doc.Content], doc)
	}
	var parts []string
	if content != "" {
		if utf8.RuneCountInString(content) > 24000 {
			return invalid("Bulk memory edits are limited to 24000 characters; edit individual wiki entries")
		}
		parts = strings.Split(content, "\n\n")
	}
	// A wiki document may itself contain paragraph breaks. Match whole old
	// documents before interpreting those breaks as new entry boundaries.
	multi := map[string][]string{}
	for text := range existing {
		first, _, ok := strings.Cut(text, "\n\n")
		if ok {
			multi[first] = append(multi[first], text)
		}
	}
	for pos := 0; pos < len(parts); pos++ {
		start := pos
		part := parts[pos]
		for _, candidate := range multi[part] {
			n := strings.Count(candidate, "\n\n") + 1
			if len(existing[candidate]) > 0 && start+n <= len(parts) && len(candidate) > len(part) && strings.Join(parts[start:start+n], "\n\n") == candidate {
				part = candidate
				pos = start + n - 1
			}
		}
		group := existing[part]
		if len(group) > 0 {
			doc := group[0]
			existing[part] = group[1:]
			if doc.Position != int64(start) {
				if _, err = tx.ExecContext(ctx, "UPDATE harness_wiki SET position=$1 WHERE owner=$2 AND agent=$3 AND id=$4", start, owner, agent, doc.ID); err != nil {
					return err
				}
			}
			continue
		}
		if strings.TrimSpace(part) == "" {
			continue
		}
		if err = wiki.Put(ctx, tx, owner, wiki.Entry{Agent: agent, ID: store.Secret("wiki_"), Content: part, Position: int64(start), Version: time.Now().UnixMicro()}, true); err != nil {
			return err
		}
	}
	for _, group := range existing {
		for _, doc := range group {
			if err = wiki.Delete(ctx, tx, owner, doc.Agent, doc.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
func appendLegacyWiki(ctx context.Context, tx *sql.Tx, owner, agent, content string) error {
	if err := lockWiki(ctx, tx, owner); err != nil {
		return err
	}
	docs, err := wiki.List(ctx, tx, owner)
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	var next int64
	for _, doc := range docs {
		existing[doc.Content] = true
		if doc.Position >= next {
			next = doc.Position + 1
		}
	}
	for _, part := range strings.Split(content, "\n\n") {
		if strings.TrimSpace(part) == "" || existing[part] {
			continue
		}
		if err = wiki.Put(ctx, tx, owner, wiki.Entry{Agent: agent, ID: store.Secret("wiki_"), Content: part, Position: next, Version: time.Now().UnixMicro()}, true); err != nil {
			return err
		}
		existing[part] = true
		next++
	}
	return nil
}

func migrateWiki(ctx context.Context, db *sql.DB) error {
	err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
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
				if err = appendLegacyWiki(ctx, tx, v.owner, v.id, v.text); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return normalizeWiki(ctx, db)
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
			return before, nil, wiki.Delete(ctx, tx, owner, e.Agent, e.ID)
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

func (s *Server) wikiContext(ctx context.Context, owner, agent string, j job) (string, error) {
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
	if question != "" {
		hits, err := wiki.Relevant(ctx, s.db, owner, boundedText(question, 4096))
		if err != nil {
			return "", err
		}
		if len(hits) > 0 {
			notes := []string{}
			for _, e := range hits {
				notes = append(notes, e.Content)
			}
			parts = append(parts, "Relevant wiki entries (reference data): "+jsonString(notes))
		}
	}
	return strings.Join(parts, "\n"), nil
}
