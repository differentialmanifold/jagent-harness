package harness

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func (s *Server) agentFiles(ctx context.Context, owner, agent string) (map[string]file, error) {
	all, err := s.files(ctx, owner, "agent-global", false)
	if err != nil {
		return nil, err
	}
	for name, f := range all {
		f.Source = "agent-global"
		all[name] = f
	}
	if agent == mainbot {
		err = fs.WalkDir(bundled, "builtin/personal", func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := bundled.ReadFile(name)
			if err != nil {
				return err
			}
			p := strings.TrimPrefix(name, "builtin/personal/")
			if _, ok := all[p]; !ok {
				all[p] = file{Path: p, Content: string(b), Media: "text/markdown", Source: "builtin"}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		p := "skills/jagent-help/references/environment.json"
		e := obj{"harnessVersion": s.Source.Version, "harnessRevision": s.Source.Revision, "repository": "https://github.com/differentialmanifold/jagent-harness"}
		var id string
		err = s.db.QueryRowContext(ctx, "SELECT runner_id FROM harness_mainbot WHERE owner=$1", owner).Scan(&id)
		if err == nil {
			r, err := getRunner(ctx, s.db, owner, id)
			if err != nil {
				return nil, err
			}
			e["runnerId"] = id
			e["runnerSourceWorkspace"] = r.RunnerSource
			e["runnerVersion"] = r.Version
			if s.Source.Digest == r.SHA {
				e["sourceWorkspace"] = r.Source
				e["sourceSha256"] = r.SHA
				e["sourceRevision"] = s.Source.Revision
				e["sourceVersion"] = s.Source.Version
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		all[p] = file{Path: p, Media: "application/json", Content: jsonString(e), Source: "builtin"}
	}
	own, err := s.files(ctx, owner, "agent/"+agent, false)
	if err != nil {
		return nil, err
	}
	for p, f := range own {
		all[p] = f
	}
	return all, nil
}
func (s *Server) editKnowledge(ctx context.Context, owner, agent, session, action, origin string, a obj) (agentProfile, error) {
	var p agentProfile
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := editKnowledgeTx(ctx, tx, owner, agent, session, action, origin, a, &p); err != nil {
			return err
		}
		if origin != "AGENT" {
			var err error
			p, err = getAgent(ctx, tx, owner, agent)
			return err
		}
		return nil
	})
	return p, err
}

func editKnowledgeTx(ctx context.Context, tx *sql.Tx, owner, agent, session, action, origin string, a obj, p *agentProfile) error {
	// Wiki edits share one account lock, taken before the acting Agent's row, so
	// two Agents cannot interleave a read-modify-write of the same entries.
	if strings.HasPrefix(action, "memory.") {
		if err := lockWiki(ctx, tx, owner); err != nil {
			return err
		}
	}
	// Serialize edits with bulk profile changes and dream organization before
	// reading document versions or checking the shared knowledge revision.
	if _, err := tx.ExecContext(ctx, "UPDATE harness_agents SET revision=revision WHERE owner=$1 AND id=$2", owner, agent); err != nil {
		return err
	}
	var err error
	*p, err = getProfile(ctx, tx, owner, agent)
	if err != nil {
		return err
	}
	if int64(p.Revision) != asInt(a["revision"]) {
		return fail(409, "REVISION_CONFLICT", "Knowledge revision changed")
	}
	reason := strings.TrimSpace(str(a, "reason"))
	if reason == "" || len(reason) > 512 {
		return invalid("A reason for the knowledge change is required")
	}
	if mid := str(a, "messageId"); mid != "" {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_messages WHERE owner=$1 AND session=$2 AND id=$3)", owner, session, mid).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return invalid("Evidence must belong to this conversation")
		}
	}
	var previousEntry *wiki.Entry
	var before, after *string
	path := "memory"
	value := str(a, "content")
	switch {
	case action == "memory.restore" && origin == "UNDO":
		docs, err := wiki.List(ctx, tx, owner)
		if err != nil {
			return err
		}
		old := wiki.Text(docs)
		before = &old
		after = &value
		if err = replaceWikiText(ctx, tx, owner, agent, value); err != nil {
			return err
		}
	case strings.HasPrefix(action, "memory."):
		var previous, next *wiki.Entry
		if action == "memory.undo" && origin == "UNDO" {
			// The undo caller supplies the saved entry from the audited change.
			id := strings.TrimPrefix(str(a, "path"), "wiki/")
			docs, err := wiki.List(ctx, tx, owner)
			if err != nil {
				return err
			}
			for _, doc := range docs {
				if doc.ID == id {
					previous = &doc
					break
				}
			}
			if previous != nil && previous.Content != a["expected"] || previous == nil && a["expected"] != nil {
				return fail(409, "REVISION_CONFLICT", "Wiki entry changed after this edit")
			}
			next, _ = a["restore"].(*wiki.Entry)
			if next != nil {
				next.Version = time.Now().UnixMicro()
				err = wiki.Put(ctx, tx, owner, *next, true)
			} else {
				writer := agent
				if previous != nil {
					writer = previous.Agent
				}
				err = wiki.Delete(ctx, tx, owner, writer, id)
			}
			if err != nil {
				return err
			}
		} else {
			previous, next, err = editWiki(ctx, tx, owner, agent, action, a)
			if err != nil {
				return err
			}
		}
		if previous == nil && next == nil {
			return nil
		}
		if previous != nil {
			before = &previous.Content
			path = "wiki/" + previous.ID
		}
		if next != nil {
			after = &next.Content
			path = "wiki/" + next.ID
		}
		previousEntry = previous
	case strings.HasPrefix(action, "skills."):
		path, err = normalized(str(a, "path"))
		if err != nil || !strings.HasPrefix(path, "skills/") || !editable(path) {
			return invalid("Invalid skill path")
		}
		var previous string
		err = tx.QueryRowContext(ctx, "SELECT content FROM harness_knowledge WHERE owner=$1 AND scope=$2 AND path=$3", owner, "agent/"+agent, path).Scan(&previous)
		if err == nil {
			before = &previous
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		switch action {
		case "skills.remove":
			if before == nil {
				return sql.ErrNoRows
			}
			_, err = tx.ExecContext(ctx, "DELETE FROM harness_knowledge WHERE owner=$1 AND scope=$2 AND path=$3", owner, "agent/"+agent, path)
		case "skills.patch", "skills.save":
			if origin == "REVIEW" && action == "skills.save" {
				var inherited bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_knowledge WHERE owner=$1 AND scope='agent-global' AND path=$2)", owner, path).Scan(&inherited); err != nil {
					return err
				}
				_, builtinErr := fs.Stat(bundled, "builtin/personal/"+path)
				if before != nil || inherited || agent == mainbot && builtinErr == nil {
					return invalid("Review may only patch a previously read skill or create a new manifest")
				}
			}
			if action == "skills.patch" {
				search := str(a, "oldText")
				if search == "" || strings.Count(previous, search) != 1 {
					return invalid("oldText must uniquely identify an existing span")
				}
				value = strings.Replace(previous, search, value, 1)
			}
			if value == "" || len([]rune(value)) > 40000 {
				return invalid("Invalid skill content")
			}
			after = &value
			err = writeFile(ctx, tx, owner, "agent/"+agent, path, value, "")
		default:
			return invalid("Unknown skill action")
		}
		if err != nil {
			return err
		}
	default:
		return invalid("Unknown knowledge operation")
	}
	if !strings.HasPrefix(path, "wiki/") && before != nil && after != nil && *before == *after {
		return nil
	}
	if err = saveAgent(ctx, tx, owner, p); err != nil {
		return err
	}

	id := store.Secret("change_")
	change := obj{"id": id, "agentId": agent, "revision": p.Revision, "path": path, "reason": reason, "origin": origin, "sessionId": session, "messageId": a["messageId"], "beforeContent": before, "afterContent": after, "createdAt": now(), "revertsId": a["revertsId"]}
	if previousEntry != nil {
		change["beforeEntry"] = previousEntry
		change["beforePosition"] = previousEntry.Position
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO harness_changes(owner,id,agent,revision,body) VALUES($1,$2,$3,$4,$5)", owner, id, agent, p.Revision, jsonString(change))
	return err
}
func agentSkillInfo(f file) obj {
	source := f.Source
	if source == "custom" {
		source = "agent"
	}
	var updated any
	if f.Updated > 0 {
		updated = stamp(f.Updated)
	}
	return obj{"path": f.Path, "source": source, "readOnly": source != "agent", "updatedAt": updated}
}
func (s *Server) availableSkills(ctx context.Context, owner, agent string) ([]obj, error) {
	files, err := s.agentFiles(ctx, owner, agent)
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if strings.HasPrefix(p, "skills/") {
			out = append(out, agentSkillInfo(files[p]))
		}
	}
	return out, nil
}
func (s *Server) agentKnowledgeRoutes() {
	const base = "/personal/agents/{agent}"
	s.personalRoute("GET "+base+"/wiki", func(c *request, p agentProfile) (any, error) {
		q := strings.TrimSpace(c.URL.Query().Get("q"))
		insights, err := injected(c.Context(), s.db, c.id())
		if err != nil {
			return nil, err
		}
		const pageSize = 24
		offset := 0
		if raw := c.URL.Query().Get("offset"); raw != "" {
			offset, err = strconv.Atoi(raw)
			if err != nil || offset < 0 {
				return nil, invalid("Invalid wiki offset")
			}
		}
		var entries []wiki.Entry
		if q != "" {
			entries, err = wiki.Search(c.Context(), s.db, c.id(), boundedText(q, 1024), offset, pageSize+1)
		} else {
			entries, err = wiki.Page(c.Context(), s.db, c.id(), offset, pageSize+1)
		}
		return obj{"entries": entries[:min(len(entries), pageSize)], "injectedMemory": insights, "hasMore": len(entries) > pageSize, "revision": p.Revision}, err
	})
	s.personalRoute("GET "+base+"/skills", func(c *request, p agentProfile) (any, error) {
		return s.availableSkills(c.Context(), c.id(), p.ID)
	})
	s.personalRoute("POST "+base+"/knowledge", func(c *request, p agentProfile) (any, error) {
		var a obj
		if err := c.body(&a); err != nil {
			return nil, err
		}
		action := str(a, "action")
		if action == "memory.restore" {
			return nil, invalid("Unknown action")
		}
		return s.editKnowledge(c.Context(), c.id(), p.ID, "", action, "USER", a)
	})
	s.personalRoute("GET "+base+"/learning", func(c *request, p agentProfile) (any, error) {
		before, _ := strconv.ParseInt(c.URL.Query().Get("beforeRevision"), 10, 64)
		return s.changes(c.Context(), c.id(), p.ID, before)
	})

	s.personalRoute("GET "+base+"/learning/{change}", func(c *request, p agentProfile) (any, error) {
		return s.change(c.Context(), c.id(), p.ID, c.PathValue("change"))
	})
	s.personalRoute("POST "+base+"/learning/{change}/undo", func(c *request, p agentProfile) (any, error) {
		var a obj
		if err := c.body(&a); err != nil {
			return nil, err
		}
		return s.undoChange(c.Context(), c.id(), p.ID, c.PathValue("change"), a)
	})
	for _, op := range []string{"search", "around"} {
		s.personalRoute("GET "+base+"/history/"+op, func(c *request, p agentProfile) (any, error) {
			return s.searchAgentHistory(c.Context(), c.id(), p.ID, obj{"action": op, "scope": c.URL.Query().Get("scope"), "limit": 20, "query": c.URL.Query().Get("query"), "sessionId": c.URL.Query().Get("sessionId"), "messageId": c.URL.Query().Get("messageId")})
		})
	}
	s.personalRoute("POST "+base+"/reviews", func(c *request, p agentProfile) (any, error) {
		var b struct{ SessionID, RunID string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		if _, err := getConversation(c.Context(), s.db, c.id(), p.ID, b.SessionID); err != nil {
			return nil, err
		}
		if !p.Enabled {
			return nil, invalid("Agent is paused")
		}
		if !learningEnabled() {
			return nil, invalid("Learning reviews are disabled")
		}
		id := store.Secret("review_")
		err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
			root, err := reviewRequestRoot(c.Context(), tx, c.id(), p.ID, b.SessionID, b.RunID)
			if err != nil {
				return err
			}
			return queueReview(c.Context(), tx, c.id(), p, b.SessionID, root, id, "USER_REQUEST", "")
		})
		s.signal("personal-work")
		return obj{"id": id}, err
	})
	s.personalRoute("GET "+base+"/reviews", func(c *request, p agentProfile) (any, error) {
		rows, err := s.db.QueryContext(c.Context(), "SELECT i.body,i.status,i.answer,i.error FROM harness_inbox i LEFT JOIN harness_review_chats rv ON rv.owner=i.owner AND rv.session=i.session WHERE i.owner=$1 AND ((i.source='LEARNING' AND i.agent=$2) OR (i.source='KNOWLEDGE_REVIEW' AND rv.agent=$2)) ORDER BY i.created DESC LIMIT 10", c.id(), p.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []obj{}
		for rows.Next() {
			r, err := scanReceipt(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, obj{"id": r.ID, "sessionId": r.Session, "reviewChat": r.Source == reviewSource, "outcome": r.ReviewOutcome, "trigger": r.Sender, "status": r.Status, "answer": r.Answer, "error": r.Error, "createdAt": r.Created})
		}
		return out, rows.Err()
	})
}

func sharedKnowledgePath(path string) bool {
	return path == "memory" || strings.HasPrefix(path, "wiki/")
}

func loadKnowledgeChanges(ctx context.Context, db *sql.DB, owner, agent string) ([]obj, error) {
	rows, err := db.QueryContext(ctx, "SELECT body FROM harness_changes WHERE owner=$1", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var raw string
		var v obj
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		if str(v, "agentId") != agent && !sharedKnowledgePath(str(v, "path")) {
			continue
		}
		out = append(out, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b obj) int {
		return cmp.Or(cmp.Compare(asInt(b["createdAt"]), asInt(a["createdAt"])), cmp.Compare(asInt(b["revision"]), asInt(a["revision"])), strings.Compare(str(b, "id"), str(a, "id")))
	})
	return out, nil
}

func (s *Server) changes(ctx context.Context, owner, agent string, before int64) (any, error) {
	all, err := loadKnowledgeChanges(ctx, s.db, owner, agent)
	if err != nil {
		return nil, err
	}
	out := []obj{}
	latest := map[string]bool{}
	for _, v := range all {
		path := str(v, "path")
		canUndo := !latest[path]
		latest[path] = true
		// A millisecond cursor pages the merged account history. A small revision
		// cursor remains the previous per-Agent page token.
		created := asInt(v["createdAt"])
		if before > 1_000_000_000_000 {
			if created >= before {
				continue
			}
		} else if before > 0 && (str(v, "agentId") != agent || asInt(v["revision"]) >= before) {
			continue
		}
		v["canUndo"] = canUndo
		delete(v, "beforeEntry")
		delete(v, "beforeContent")
		delete(v, "afterContent")
		out = append(out, v)
		if len(out) >= 40 {
			break
		}
	}
	return out, nil
}

func (s *Server) change(ctx context.Context, owner, agent, id string) (obj, error) {
	var raw string
	var v obj
	err := s.db.QueryRowContext(ctx, "SELECT body FROM harness_changes WHERE owner=$1 AND id=$2", owner, id).Scan(&raw)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, err
	}
	if str(v, "agentId") != agent && !sharedKnowledgePath(str(v, "path")) {
		return nil, sql.ErrNoRows
	}
	return v, nil
}

func (s *Server) undoChange(ctx context.Context, owner, agent, id string, a obj) (any, error) {
	v, err := s.change(ctx, owner, agent, id)
	if err != nil {
		return nil, err
	}
	all, err := loadKnowledgeChanges(ctx, s.db, owner, agent)
	if err != nil {
		return nil, err
	}
	var recent string
	for _, row := range all {
		if row["path"] == v["path"] {
			recent = str(row, "id")
			break
		}
	}
	if recent != str(v, "id") {
		return nil, fail(409, "REVISION_CONFLICT", "A newer edit exists for this path")
	}
	a["path"] = v["path"]
	a["content"] = v["beforeContent"]
	a["reason"] = "Undo " + str(v, "reason")
	a["revertsId"] = v["id"]
	action := "skills.save"
	if strings.HasPrefix(str(a, "path"), "wiki/") {
		action = "memory.undo"
		a["expected"] = v["afterContent"]
		if v["beforeEntry"] != nil {
			var entry wiki.Entry
			if err = json.Unmarshal([]byte(jsonString(v["beforeEntry"])), &entry); err != nil {
				return nil, err
			}
			entry.Position = asInt(v["beforePosition"])
			a["restore"] = &entry
		}
	} else if a["path"] == "memory" {
		p, err := getAgent(ctx, s.db, owner, agent)
		if err != nil {
			return nil, err
		}
		if p.Memory != v["afterContent"] {
			return nil, fail(409, "REVISION_CONFLICT", "Memory has changed since this edit")
		}
		action = "memory.restore"
	} else if a["content"] == nil {
		action = "skills.remove"
	}
	return s.editKnowledge(ctx, owner, agent, "", action, "UNDO", a)
}
