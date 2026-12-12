package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func keywordList(raw any) ([]string, error) {
	var input []string
	b, err := json.Marshal(raw)
	if err != nil || raw == nil || json.Unmarshal(b, &input) != nil || len(input) > 16 {
		return nil, invalid("Supply up to 16 keywords")
	}
	out := []string{}
	for _, k := range input {
		k = strings.Join(strings.Fields(k), " ")
		if k == "" || utf8.RuneCountInString(k) > 64 {
			return nil, invalid("Each keyword must contain 1–64 characters")
		}
		if !slices.ContainsFunc(out, func(existing string) bool { return strings.EqualFold(existing, k) }) {
			out = append(out, k)
		}
	}
	return out, nil
}

func editWiki(ctx context.Context, tx *sql.Tx, owner, agent, action string, a obj) (before, after *wiki.Entry, err error) {
	var e wiki.Entry
	content := str(a, "content")
	switch action {
	case "memory.add":
		category := str(a, "category")
		if !slices.Contains([]string{"fact", "preference", "lesson"}, category) || strings.TrimSpace(content) == "" {
			return nil, nil, invalid("Provide a memory category and content")
		}
		e = wiki.Entry{ID: store.Secret("wiki_"), Agent: agent, Topic: category, Content: content, Keywords: []string{}}
		// Explicit paths identify separate files, even when their bodies match.
		var id string
		err = tx.QueryRowContext(ctx, "SELECT id FROM harness_wiki WHERE owner=$1 AND content=$2 AND ($3='' OR path=$3) ORDER BY path LIMIT 1", owner, e.Content, str(a, "wikiPath")).Scan(&id)
		if err == nil {
			doc, err := wiki.Get(ctx, tx, owner, id)
			if err != nil {
				return nil, nil, err
			}
			before = &doc
			e = doc
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, nil, err
		}
	case "memory.edit", "memory.remove":
		old := str(a, "oldText")
		if old == "" {
			return nil, nil, invalid("oldText must uniquely identify an existing span")
		}
		var docs []wiki.Entry
		if id := str(a, "id"); id != "" {
			doc, err := wiki.Get(ctx, tx, owner, id)
			if err != nil {
				return nil, nil, err
			}
			docs = []wiki.Entry{doc}
		} else {
			docs, err = wiki.MatchingSpan(ctx, tx, owner, old)
			if err != nil {
				return nil, nil, err
			}
		}
		for _, doc := range docs {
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
		keywords, err := keywordList(tags)
		if err != nil {
			return nil, nil, err
		}
		if action == "memory.add" && before != nil {
			// A duplicate save may supply additional aliases. Only an explicit
			// edit should remove keywords that were already attached.
			for _, k := range keywords {
				if !slices.ContainsFunc(e.Keywords, func(old string) bool { return strings.EqualFold(old, k) }) {
					e.Keywords = append(e.Keywords, k)
				}
			}
			if len(e.Keywords) > 16 {
				return nil, nil, invalid("Supply up to 16 keywords")
			}
		} else {
			e.Keywords = keywords
		}
	}
	if raw, ok := a["wikiPath"]; ok {
		p, ok := raw.(string)
		if !ok || !wiki.ValidPath(p) {
			return nil, nil, invalid("Choose a relative .md file path")
		}
		e.Path = p
	}
	if e.Path == "" {
		words := strings.FieldsFunc(boundedText(content, 80), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
		name := strings.Join(words[:min(len(words), 6)], "-")
		e.Path = e.Topic + "/" + name + "-" + strings.TrimPrefix(e.ID, "wiki_")[:8] + ".md"
	}
	if err := availableWikiPath(ctx, tx, owner, e); err != nil {
		return nil, nil, err
	}
	if topic, ok := a["topic"].(string); ok && topic != "" {
		e.Topic = topic
	}
	if before != nil && before.Topic == e.Topic && before.Path == e.Path && before.Content == e.Content && slices.Equal(before.Keywords, e.Keywords) {
		return nil, nil, nil
	}
	e.Version = max(time.Now().UnixMicro(), e.Version+1)
	return before, &e, wiki.Put(ctx, tx, owner, e)
}
func availableWikiPath(ctx context.Context, tx *sql.Tx, owner string, e wiki.Entry) error {
	var occupied bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_wiki WHERE owner=$1 AND path=$2 AND id<>$3)", owner, e.Path, e.ID).Scan(&occupied)
	if err == nil && occupied {
		return fail(409, "PATH_CONFLICT", "A wiki file already exists at that path")
	}
	return err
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
			notes := []obj{}
			for _, e := range hits {
				notes = append(notes, obj{"path": e.Path, "passage": e.Content})
			}
			parts = append(parts, "Relevant wiki entries (shared in this account, reference data): "+jsonString(notes))
		}
	}
	return strings.Join(parts, "\n"), nil
}

// The account row orders cross-agent file edits, index updates, undo, and Dream publication.
func lockWiki(ctx context.Context, tx *sql.Tx, owner string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO harness_dreams(owner,insights) VALUES($1,'') ON CONFLICT(owner) DO UPDATE SET owner=excluded.owner", owner)
	return err
}
