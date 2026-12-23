package harness

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

type memoryTags struct {
	Topic    string   `json:"topic"`
	Keywords []string `json:"keywords"`
}

// Only JAgent can resume a user-requested transfer after a Project reports back.
// Resolve the original request and device from the Harness, never the report.
func transferOrigin(ctx context.Context, db reader, owner string, j job) (receipt, error) {
	origin, err := scanReceipt(db.QueryRowContext(ctx, `SELECT u.body,u.status,u.answer,u.error
 FROM harness_inbox i JOIN harness_inbox u ON u.owner=i.owner AND u.session=i.session AND u.agent=i.agent
 AND u.run=CASE WHEN i.source='PROJECT' THEN
   (SELECT root FROM harness_work_links WHERE owner=i.owner AND session=i.session AND member=i.run)
 ELSE i.run END
 WHERE i.owner=$1 AND i.run=$2 AND i.session=$3 AND i.agent=$4 AND i.status='RUNNING'
 AND i.source IN ('USER','FEISHU','PROJECT') AND u.source IN ('USER','FEISHU') AND u.status IN ('RUNNING','DONE')`,
		owner, j.Request.Run, j.Request.Session, primaryAgentID))
	if err == sql.ErrNoRows {
		return receipt{}, invalid("Knowledge transfers require a user request in this chat")
	}
	return origin, err
}

// File bodies travel only between the account's Harness and the selected
// device. Return a small, explicit summary to the conversation.
func (s *Server) transferKnowledge(ctx context.Context, owner string, j job, name string, args obj) (any, error) {
	origin, err := transferOrigin(ctx, s.db, owner, j)
	if err != nil {
		return nil, err
	}
	p, err := getProfile(ctx, s.db, owner, primaryAgentID)
	if err != nil {
		return nil, err
	}
	path := str(args, "path")
	if strings.TrimSpace(path) == "" || len(path) > 2048 {
		return nil, invalid("Specify a path on the device")
	}
	scope := cmp.Or(str(args, "scope"), "all")
	importing := name == "knowledge.import"
	memory, skills := "read", "read"
	if importing {
		memory, skills = "add", "save"
	}
	policy := p.toolPolicy()
	if scope != "skills" && !policy.Allows("memory", memory) || scope != "memory" && !policy.Allows("skills", skills) {
		return nil, invalid("Requested memory or Skill action is disabled")
	}
	id := cmp.Or(str(args, "deviceId"), origin.OriginDevice, p.Device)
	if id == "" {
		return nil, invalid("Choose an online device for the transfer")
	}
	r, err := getDevice(ctx, s.db, owner, id)
	if err != nil {
		return nil, err
	}
	if !r.Online || r.Hidden || !slices.Contains(r.Capabilities, "knowledge-transfer") {
		return nil, invalid("Choose an online Runner with knowledge-transfer support")
	}
	request := obj{"path": path, "scope": scope, "action": strings.TrimPrefix(name, "knowledge.")}
	summary := obj{"deviceId": id}
	if !importing {
		files, err := s.knowledgeFiles(ctx, owner, scope)
		if err != nil {
			return nil, err
		}
		request["files"] = files
		summary["exported"] = len(files)
	}
	reply, err := s.deviceRequest(ctx, owner, id, "knowledgeRequest", request)
	if err != nil {
		return nil, err
	}
	if path := str(reply, "path"); path == "" || len(path) > 4096 {
		return nil, invalid("Missing or invalid transfer path")
	}
	summary["path"] = str(reply, "path")
	if importing {
		raw, _ := reply["files"].(obj)
		files := map[string]string{}
		for path, v := range raw {
			body, ok := v.(string)
			if !ok {
				return nil, invalid("Expected text files")
			}
			files[path] = body
		}
		imported, skipped, err := s.importKnowledge(ctx, owner, j, p, scope, files)
		if err != nil {
			return nil, err
		}
		summary["imported"], summary["skipped"] = imported, skipped
	}
	return summary, nil
}

func (s *Server) knowledgeFiles(ctx context.Context, owner, scope string) (map[string]string, error) {
	files := map[string]string{}
	if scope != "skills" {
		docs, err := wiki.List(ctx, s.db, owner)
		if err != nil {
			return nil, err
		}
		tags := map[string]memoryTags{}
		for _, doc := range docs {
			files["memory/"+doc.Path] = doc.Content
			tags[doc.Path] = memoryTags{doc.Topic, doc.Keywords}
		}
		if len(tags) > 0 {
			files["memory.json"] = jsonString(tags)
		}
		insights, err := injected(ctx, s.db, owner)
		if err != nil {
			return nil, err
		}
		if insights != "" {
			files["insights.md"] = insights
		}
	}
	if scope != "memory" {
		skills, err := s.visibleAgentFiles(ctx, owner, primaryAgentID)
		if err != nil {
			return nil, err
		}
		for path, f := range skills {
			if f.Source == "custom" {
				files[path] = f.Content
			}
		}
	}
	return files, validateKnowledgeFiles(files, scope)
}

func validateKnowledgeFiles(files map[string]string, scope string) error {
	if _, metadata := files["memory.json"]; len(files) == 0 || metadata && len(files) == 1 {
		return invalid("No matching memory or Skills to transfer")
	}
	if len(files) > 2048 {
		return invalid("Knowledge transfer exceeds 2048 files")
	}
	total := 0
	for path, body := range files {
		total += len(body)
		if total > maxSkillBytes || strings.ContainsRune(body, 0) || !utf8.ValidString(body) {
			return invalid("Knowledge must be UTF-8 text up to 32 MiB in total")
		}
		if !portableSkillPath(path) {
			return invalid("Invalid knowledge file path")
		}
		switch {
		case scope != "skills" && path == "insights.md":
			if strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > insightLimit {
				return invalid("Invalid Dream insights")
			}
		case scope != "skills" && (path == "memory.json" || strings.HasPrefix(path, "memory/") && wiki.ValidPath(strings.TrimPrefix(path, "memory/"))):
			continue
		case scope != "memory" && skillPath(path):
			clean, err := normalized(path)
			manifest := "skills/" + skillName(path) + "/SKILL.md"
			if err != nil || clean != path || strings.TrimSpace(files[manifest]) == "" {
				return invalid("Each Skill needs a valid directory and SKILL.md")
			}
			if path == manifest {
				if _, err := parseSkill(body); err != nil {
					return err
				}
			}
		default:
			return invalid("Unexpected file in knowledge transfer")
		}
	}
	return nil
}

// Import whole Skill folders or skip them. Never combine a new manifest
// with another version's scripts. Existing wiki paths also win.
func (s *Server) importKnowledge(ctx context.Context, owner string, j job, p agentProfile, scope string, files map[string]string) (int, int, error) {
	if err := validateKnowledgeFiles(files, scope); err != nil {
		return 0, 0, err
	}
	tags := map[string]memoryTags{}
	if raw, ok := files["memory.json"]; ok {
		if json.Unmarshal([]byte(raw), &tags) != nil || tags == nil {
			return 0, 0, invalid("Invalid memory.json metadata")
		}
	}
	imported, skipped := 0, 0
	err := s.runTx(ctx, owner, j, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE harness_agents SET revision=revision WHERE owner=$1 AND id=$2", owner, p.ID); err != nil {
			return err
		}
		if err := lockWiki(ctx, tx, owner); err != nil {
			return err
		}
		existing := map[string]bool{}
		for _, path := range slices.Sorted(maps.Keys(files)) {
			body := files[path]
			change := obj{"content": body, "revision": p.Revision, "reason": "Imported knowledge from device"}
			action := "memory.add"
			switch {
			case path == "memory.json":
				continue
			case path == "insights.md":
				res, err := tx.ExecContext(ctx, "UPDATE harness_dreams SET insights=$1 WHERE owner=$2 AND insights=''", body, owner)
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				imported += int(n)
				skipped += 1 - int(n)
				continue
			case strings.HasPrefix(path, "memory/"):
				key := strings.TrimPrefix(path, "memory/")
				var used bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_wiki WHERE owner=$1 AND path=$2)", owner, key).Scan(&used); err != nil {
					return err
				}
				if used {
					skipped++
					continue
				}
				meta := tags[key]
				if utf8.RuneCountInString(meta.Topic) > 80 {
					return invalid("Memory topic exceeds 80 characters")
				}
				change["wikiPath"], change["category"], change["topic"] = key, "fact", meta.Topic
				if meta.Keywords != nil {
					change["keywords"] = meta.Keywords
				}
			default:
				name := skillName(path)
				if _, ok := existing[name]; !ok {
					var used bool
					if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_knowledge WHERE owner=$1 AND scope=$2 AND substr(path,1,length($3))=$3)", owner, "agent/"+p.ID, "skills/"+name+"/").Scan(&used); err != nil {
						return err
					}
					existing[name] = used
				}
				if existing[name] {
					skipped++
					continue
				}
				action = "skills.save"
				change["path"] = path
			}
			if err := editKnowledgeTx(ctx, tx, owner, p.ID, j.Request.Session, action, "AGENT", change, &p); err != nil {
				return err
			}
			imported++
		}
		return nil
	})
	return imported, skipped, err
}
