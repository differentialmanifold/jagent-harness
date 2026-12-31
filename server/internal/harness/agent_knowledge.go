package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

func (s *Server) agentFiles(ctx context.Context, owner, agent string, manifestsOnly bool) (map[string]file, error) {
	all, err := s.readFiles(ctx, owner, "agent/"+agent, manifestsOnly)
	if err != nil {
		return nil, err
	}
	maps.Copy(all, codingSkills)
	if agent == primaryAgentID {
		maps.Copy(all, personalSkills)
	}
	if manifestsOnly {
		maps.DeleteFunc(all, func(p string, _ file) bool { return !strings.HasSuffix(p, "/SKILL.md") })
		return all, nil
	}
	if agent == primaryAgentID {
		p := "skills/jagent-help/references/environment.json"
		e := obj{"harnessVersion": s.Source.Version, "harnessRevision": s.Source.Revision, "repository": "https://github.com/differentialmanifold/jagent-harness"}
		var id string
		err = s.db.QueryRowContext(ctx, "SELECT device_id FROM harness_default_device WHERE owner=$1", owner).Scan(&id)
		if err == nil {
			r, err := getDevice(ctx, s.db, owner, id)
			if err != nil {
				return nil, err
			}
			e["deviceId"] = id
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
	return all, nil
}
func (s *Server) editKnowledge(ctx context.Context, owner, agent, session, action, origin string, a obj) (agentProfile, error) {
	var p agentProfile
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := editKnowledgeTx(ctx, tx, owner, agent, session, action, origin, a, &p); err != nil {
			return err
		}
		return nil
	})
	return p, err
}

func editKnowledgeTx(ctx context.Context, tx *sql.Tx, owner, agent, session, action, origin string, a obj, p *agentProfile) error {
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
	if reason == "" || utf8.RuneCountInString(reason) > 512 {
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
	var previousEntry, afterEntry *wiki.Entry
	var before, after *string
	var path string
	value := str(a, "content")
	switch {
	case strings.HasPrefix(action, "memory."):
		var previous, next *wiki.Entry
		if err := lockWiki(ctx, tx, owner); err != nil {
			return err
		}
		if action == "memory.undo" && origin == "UNDO" {
			// The undo caller supplies the saved entry from the audited change.
			id := strings.TrimPrefix(str(a, "path"), "wiki/")
			doc, err := wiki.Get(ctx, tx, owner, id)
			if err == nil {
				previous = &doc
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if previous != nil && (previous.Content != a["expected"] || previous.Version != asInt(a["expectedVersion"])) || previous == nil && a["expected"] != nil {
				return fail(409, "REVISION_CONFLICT", "Wiki entry changed after this edit")
			}
			next, _ = a["restore"].(*wiki.Entry)
			if next != nil {
				if err := availableWikiPath(ctx, tx, owner, *next); err != nil {
					return err
				}
				next.Version = time.Now().UnixMicro()
				err = wiki.Put(ctx, tx, owner, *next)
			} else {
				err = wiki.Delete(ctx, tx, owner, id)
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
		afterEntry = next
	case strings.HasPrefix(action, "skills."):
		path, err = normalized(str(a, "path"))
		if err != nil || !skillPath(path) || !portableSkillPath(path) {
			return invalid("Invalid skill path")
		}
		manifest := "skills/" + skillName(path) + "/SKILL.md"
		_, system := codingSkills[manifest]
		_, handbook := personalSkills[manifest]
		if system || agent == primaryAgentID && handbook {
			return invalid("Built-in Skills are read-only")
		}
		if origin != "USER" {
			if err := checkSkillEdit(ctx, tx, owner, agent, path); err != nil {
				return err
			}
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
			if origin == "REVIEW" && action == "skills.save" && before != nil {
				return invalid("Review may only patch a previously read skill or create a new manifest")
			}
			if action == "skills.patch" {
				search := str(a, "oldText")
				if search == "" || strings.Count(previous, search) != 1 {
					return invalid("oldText must uniquely identify an existing span")
				}
				value = strings.Replace(previous, search, value, 1)
			}
			if len(value) > maxSkillBytes || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
				return invalid("Skill files must be UTF-8 text up to 32 MiB")
			}
			if strings.HasSuffix(path, "/SKILL.md") && strings.TrimSpace(value) == "" {
				return invalid("SKILL.md cannot be empty")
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
	resource := path
	if !strings.HasPrefix(path, "wiki/") {
		resource = "agent/" + agent + "/" + path
	}
	if origin == "UNDO" {
		var latest string
		if err := tx.QueryRowContext(ctx, "SELECT id FROM harness_changes WHERE owner=$1 AND resource=$2 ORDER BY sequence DESC LIMIT 1", owner, resource).Scan(&latest); err != nil {
			return err
		}
		if latest != str(a, "revertsId") {
			return fail(409, "REVISION_CONFLICT", "A newer edit exists for this path")
		}
	}
	if !strings.HasPrefix(path, "wiki/") && before != nil && after != nil && *before == *after {
		return nil
	}
	if err = saveAgent(ctx, tx, owner, p); err != nil {
		return err
	}

	id := store.Secret("change_")
	change := obj{"id": id, "agentId": agent, "revision": p.Revision, "path": path, "reason": reason, "origin": origin, "sessionId": session, "messageId": a["messageId"], "beforeContent": before, "afterContent": after, "createdAt": now(), "revertsId": a["revertsId"]}
	if afterEntry != nil {
		change["afterVersion"] = afterEntry.Version
	}
	if previousEntry != nil {
		change["beforeEntry"] = previousEntry
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO harness_changes(owner,id,agent,revision,body,resource,sequence)
 SELECT $1,$2,$3,$4,$5,$6,COALESCE(MAX(sequence),0)+1 FROM harness_changes WHERE owner=$1 AND resource=$6`, owner, id, agent, p.Revision, jsonString(change), resource)
	return err
}
func agentSkillInfo(f file) obj {
	info := f.view(false)
	if f.Source == "custom" {
		info["source"] = "agent"
	}
	return info
}
func (s *Server) availableSkills(ctx context.Context, owner, agent string) ([]obj, error) {
	files, err := s.agentFiles(ctx, owner, agent, false)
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
	s.personalRoute("GET "+base+"/wiki/{file}", func(c *request, p agentProfile) (any, error) {
		return wiki.Get(c.Context(), s.db, c.id(), c.PathValue("file"))
	})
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
			files, err := wiki.Files(c.Context(), s.db, c.id())
			return obj{"files": files, "injectedMemory": insights, "revision": p.Revision}, err
		}
		return obj{"entries": entries[:min(len(entries), pageSize)], "injectedMemory": insights, "hasMore": len(entries) > pageSize, "revision": p.Revision}, err
	})
	s.personalRoute("POST "+base+"/skills", s.saveSkillFiles)
	s.personalRoute("POST "+base+"/skills/import", s.importSkills)
	s.personalRoute("GET "+base+"/skills/export", s.exportSkills)
	s.personalRoute("GET "+base+"/skills", func(c *request, p agentProfile) (any, error) {
		files, err := s.availableSkills(c.Context(), c.id(), p.ID)
		return obj{"revision": p.Revision, "files": files}, err
	})
	s.personalRoute("POST "+base+"/knowledge", func(c *request, p agentProfile) (any, error) {
		var a obj
		if err := c.body(&a); err != nil {
			return nil, err
		}
		action := str(a, "action")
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
		id := store.Secret("review_")
		err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
			var paused bool
			if err := tx.QueryRowContext(c.Context(), "SELECT EXISTS (SELECT 1 FROM harness_agent_settings WHERE owner=$1 AND NOT review)", c.id()).Scan(&paused); err != nil {
				return err
			}
			if paused || !learningEnabled() {
				return invalid("Learning reviews are disabled")
			}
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
		rows, err := s.db.QueryContext(c.Context(), "SELECT i.body,i.status,i.answer,i.error FROM harness_inbox i JOIN harness_review_chats rv ON rv.owner=i.owner AND rv.session=i.session WHERE i.owner=$1 AND i.source='KNOWLEDGE_REVIEW' AND rv.agent=$2 ORDER BY i.created DESC LIMIT 10", c.id(), p.ID)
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

func (s *Server) changes(ctx context.Context, owner, agent string, before int64) ([]obj, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT body,NOT EXISTS(SELECT 1 FROM harness_changes newer WHERE newer.owner=c.owner AND newer.resource=c.resource AND newer.sequence>c.sequence)
 FROM harness_changes c WHERE owner=$1 AND agent=$2 AND ($3=0 OR revision<$3) ORDER BY revision DESC LIMIT 40`, owner, agent, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}

	for rows.Next() {
		var raw string
		var v obj
		var canUndo bool
		if err = rows.Scan(&raw, &canUndo); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		v["canUndo"] = canUndo
		delete(v, "beforeEntry")
		delete(v, "beforeContent")
		delete(v, "afterContent")
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Server) change(ctx context.Context, owner, agent, id string) (obj, error) {
	var raw string
	var v obj
	err := s.db.QueryRowContext(ctx, "SELECT body FROM harness_changes WHERE owner=$1 AND agent=$2 AND id=$3", owner, agent, id).Scan(&raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &v)
	}
	return v, err
}

func (s *Server) undoChange(ctx context.Context, owner, agent, id string, a obj) (any, error) {
	v, err := s.change(ctx, owner, agent, id)
	if err != nil {
		return nil, err
	}
	a["path"] = v["path"]
	a["content"] = v["beforeContent"]
	a["reason"] = "Undo " + str(v, "reason")
	a["revertsId"] = v["id"]
	action := "skills.save"
	if strings.HasPrefix(str(a, "path"), "wiki/") {
		action = "memory.undo"
		a["expected"] = v["afterContent"]
		a["expectedVersion"] = v["afterVersion"]
		if v["beforeEntry"] != nil {
			var entry wiki.Entry
			if err = json.Unmarshal([]byte(jsonString(v["beforeEntry"])), &entry); err != nil {
				return nil, err
			}
			a["restore"] = &entry
		}
	} else if a["content"] == nil {
		action = "skills.remove"
	}
	return s.editKnowledge(ctx, owner, agent, "", action, "UNDO", a)
}
