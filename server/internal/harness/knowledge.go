package harness

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"embed"
	"errors"

	"fmt"
	"io"
	"io/fs"
	"maps"
	"mime"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

//go:embed builtin
var bundled embed.FS

type file struct {
	Path, Content, Media, Source string
	Created, Updated             int64
}

func (f file) view(content bool) obj {
	dir := path.Dir(f.Path)
	if dir == "." {
		dir = ""
	}
	o := obj{"path": f.Path, "uri": f.Path, "name": path.Base(f.Path), "directory": dir, "contentType": f.Media, "bytes": len(f.Content), "source": f.Source, "readOnly": f.Source != "custom"}
	if f.Created > 0 {
		o["createdAt"] = stamp(f.Created)
		o["updatedAt"] = stamp(f.Updated)
	}
	if content {
		o["content"] = f.Content
	}
	return o
}
func normalized(p string) (string, error) {
	var parts []string
	for _, v := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		v = strings.TrimSpace(v)
		if v == ".." {
			return "", invalid("Invalid knowledge path")
		}
		if v != "" && v != "." {
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return "", invalid("File path is required")
	}
	return strings.Join(parts, "/"), nil
}
func editable(p string) bool {
	parts := strings.Split(p, "/")
	return p == "AGENTS.md" || len(parts) >= 3 && parts[0] == "skills" && (path.Base(p) != "SKILL.md" || len(parts) == 3)
}
func (s *Server) scope(c *request) (string, error) {
	switch v := c.URL.Query().Get("scope"); v {
	case "", "global":
		return "global", nil
	case "agent-global":
		return v, nil
	case "project":
		ss, err := getSession(c.Context(), s.db, c.id(), c.URL.Query().Get("sessionId"))
		return "project/" + ss.Project, err
	default:
		return "", invalid("Unknown knowledge scope")
	}
}
func (s *Server) files(ctx context.Context, owner, scope string, inherit bool) (map[string]file, error) {
	files := map[string]file{}
	if id, ok := strings.CutPrefix(scope, "project/"); ok {
		p, err := getProject(ctx, s.db, owner, id)
		if err != nil {
			return nil, err
		}
		if p.Runner != "" && slices.Contains(p.Enabled, "bash") {
			r, err := getRunner(ctx, s.db, owner, p.Runner)
			if err != nil {
				return nil, err
			}
			if slices.Contains(r.Capabilities, "coding") || slices.Contains(r.Capabilities, "browser-research") {
				err = fs.WalkDir(bundled, "builtin/coding", func(name string, d fs.DirEntry, err error) error {
					if err != nil || d.IsDir() {
						return err
					}
					b, err := bundled.ReadFile(name)
					if err != nil {
						return err
					}
					p := strings.TrimPrefix(name, "builtin/coding/")
					files[p] = file{Path: p, Content: string(b), Media: "text/markdown", Source: "builtin"}
					return nil
				})
				if err != nil {
					return nil, err
				}
			}
		}
		globals, err := s.files(ctx, owner, "global", false)
		if err != nil {
			return nil, err
		}
		for p, f := range globals {
			if _, ok := files[p]; ok || inherit {
				f.Source = "global"
				files[p] = f
			}
		}
	}
	rows, err := s.db.QueryContext(ctx, "SELECT path,content,media,created,updated FROM harness_knowledge WHERE owner=$1 AND scope=$2", owner, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		f := file{Source: "custom"}
		if err := rows.Scan(&f.Path, &f.Content, &f.Media, &f.Created, &f.Updated); err != nil {
			return nil, err
		}
		files[f.Path] = f
	}
	return files, rows.Err()
}
func writeFile(ctx context.Context, tx *sql.Tx, owner, scope, p, content, media string) error {
	if !editable(p) {
		return invalid("Unsupported knowledge path")
	}
	if media == "" {
		media = mime.TypeByExtension(path.Ext(p))
		if media == "" {
			media = "text/plain"
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO harness_knowledge(owner,scope,path,content,media,created,updated) VALUES($1,$2,$3,$4,$5,$6,$6) ON CONFLICT(owner,scope,path) DO UPDATE SET content=excluded.content,media=excluded.media,updated=excluded.updated`, owner, scope, p, content, media, now())
	return err
}
func manifests(files map[string]file) []obj {
	out := []obj{}
	for _, k := range slices.Sorted(maps.Keys(files)) {
		parts := strings.Split(k, "/")
		if len(parts) != 3 || parts[0] != "skills" || parts[2] != "SKILL.md" {
			continue
		}
		f := files[k]
		name := parts[1]
		desc := ""
		for _, line := range strings.Split(f.Content, "\n") {
			if v, ok := strings.CutPrefix(line, "description:"); ok {
				desc = strings.Trim(strings.TrimSpace(v), "'\"")
				break
			}
		}
		out = append(out, obj{"name": name, "description": desc, "filePath": k, "scope": f.Source})
	}
	return out
}

var skillTool = model.Tool{Name: "skill", Description: "Load a skill instruction or resource. Use this tool for every path under skills/.", Parameters: obj{"type": "object", "properties": obj{"path": obj{"type": "string", "description": "Skill resource path under skills/{skill}/. Use the SKILL.md path shown in Available skills. For relative references in SKILL.md, resolve them against the SKILL.md directory and pass the full resolved skill path to the skill tool."}}, "additionalProperties": false, "required": []string{"path"}}}

func (s *Server) projectPrompt(ctx context.Context, owner string, j job) ([]model.Tool, string, error) {
	if j.Agent != "" {
		tools, prompt, err := s.personalPrompt(ctx, owner, j)
		if err != nil {
			return tools, prompt, err
		}
		agent := j.Agent
		if j.RepairTarget != "" {
			agent = ""
		}
		memory, err := s.wikiContext(ctx, owner, agent, j)
		if memory != "" {
			prompt += "\n" + memory
		}
		return tools, prompt, err
	}
	agent := ""
	scope := "global"
	if j.Request.Session != "" {
		ss, err := getSession(ctx, s.db, owner, j.Request.Session)
		if err != nil {
			return nil, "", err
		}
		agent = ss.Agent
		scope = "project/" + ss.Project
	}
	files, err := s.files(ctx, owner, scope, true)
	if err != nil {
		return nil, "", err
	}
	base, _ := bundled.ReadFile("builtin/project-instructions.txt")
	instructions := []string{strings.TrimSpace(string(base))}
	global, err := s.files(ctx, owner, "global", false)
	if err != nil {
		return nil, "", err
	}
	if f := global["AGENTS.md"]; f.Content != "" {
		instructions = append(instructions, f.Content)
	}
	if f := files["AGENTS.md"]; f.Content != "" && f.Source != "global" {
		instructions = append(instructions, f.Content)
	}
	if j.Request.Instructions != "" {
		instructions = append(instructions, j.Request.Instructions)
	}
	if j.Workspace != "" {
		instructions = append(instructions, "Runner workspace: "+j.Workspace)
	}
	for _, skill := range manifests(files) {
		instructions = append(instructions, fmt.Sprintf("Available skill: %s (%s): %s", skill["name"], skill["filePath"], skill["description"]))
	}
	tools := slices.Clone(j.Request.Tools)
	_, enabled, err := s.skillSetting(ctx, owner)
	if err != nil {
		return nil, "", err
	}
	if enabled && !slices.ContainsFunc(tools, func(t model.Tool) bool { return t.Name == skillTool.Name }) {
		tools = append(tools, skillTool)
	}
	memory, err := s.wikiContext(ctx, owner, agent, j)
	if err != nil {
		return nil, "", err
	}
	if memory != "" {
		instructions = append(instructions, memory)
	}
	return tools, strings.Join(instructions, "\n\n"), nil
}
func (s *Server) serverTool(ctx context.Context, owner string, j job, sc call) (any, error) {
	if sc.Name == problemReplyName && j.Agent != "" && j.RepairTarget == "" {
		return nil, invalid("Call reply_to_user alone with state, a non-empty reply, and the problemId from its schema when required")
	}
	if sc.Name == outputTool.Name {
		return readOutput(ctx, owner, j, sc.Arguments)
	}
	if j.Agent != "" {
		return s.personalTool(ctx, owner, j, sc)
	}
	if sc.Name != "skill" {
		return nil, unknownTool(sc.Name)
	}
	raw, _ := sc.Arguments["path"].(string)
	p, err := normalized(raw)
	if err != nil || !strings.HasPrefix(p, "skills/") {
		return nil, invalid("Use a path under skills/")
	}
	_, enabled, err := s.skillSetting(ctx, owner)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, unknownTool(sc.Name)
	}
	scope := "global"
	if j.Request.Session != "" {
		ss, err := getSession(ctx, s.db, owner, j.Request.Session)
		if err != nil {
			return nil, err
		}
		scope = "project/" + ss.Project
	}
	files, err := s.files(ctx, owner, scope, true)
	if err != nil {
		return nil, err
	}
	if f, ok := files[p]; ok {
		return s.loadSkill(ctx, owner, j, f)
	}
	return nil, fmt.Errorf("skill file %s not found", p)
}
func (s *Server) knowledgeRoutes() {
	s.route("GET /vfs/files", business, func(c *request) (any, error) {
		scope, err := s.scope(c)
		if err != nil {
			return nil, err
		}
		files, err := s.files(c.Context(), c.id(), scope, false)
		if err != nil {
			return nil, err
		}
		out := []obj{}
		prefix := strings.Trim(c.URL.Query().Get("prefix"), "/")
		for _, p := range slices.Sorted(maps.Keys(files)) {
			if prefix == "" || p == prefix || strings.HasPrefix(p, prefix+"/") {
				out = append(out, files[p].view(false))
			}
		}
		return out, nil
	})
	s.route("GET /vfs/files/content", business, func(c *request) (any, error) {
		scope, err := s.scope(c)
		if err != nil {
			return nil, err
		}
		p, err := normalized(c.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		files, err := s.files(c.Context(), c.id(), scope, false)
		if err != nil {
			return nil, err
		}
		if f, ok := files[p]; ok {
			return f.view(true), nil
		}
		return nil, sql.ErrNoRows
	})
	s.route("PUT /vfs/files", business, func(c *request) (any, error) {
		scope, err := s.scope(c)
		if err != nil {
			return nil, err
		}
		var b struct{ Path, Content, ContentType string }
		if err = c.body(&b); err != nil {
			return nil, err
		}
		p, err := normalized(b.Path)
		if err != nil {
			return nil, err
		}
		err = store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error { return writeFile(c.Context(), tx, c.id(), scope, p, b.Content, b.ContentType) })
		if err != nil {
			return nil, err
		}
		files, err := s.files(c.Context(), c.id(), scope, false)
		return files[p].view(false), err
	})
	s.route("DELETE /vfs/files", business, func(c *request) (any, error) {
		scope, err := s.scope(c)
		if err != nil {
			return nil, err
		}
		p, err := normalized(c.URL.Query().Get("path"))
		if err != nil || !editable(p) {
			return nil, invalid("Unsupported knowledge path")
		}
		_, err = s.db.ExecContext(c.Context(), "DELETE FROM harness_knowledge WHERE owner=$1 AND scope=$2 AND path=$3", c.id(), scope, p)
		return nil, err
	})
	s.route("GET /vfs/skills/export", business, func(c *request) (any, error) {
		scope, err := s.scope(c)
		if err != nil {
			return nil, err
		}
		files, err := s.files(c.Context(), c.id(), scope, false)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, name := range slices.Sorted(maps.Keys(files)) {
			f := files[name]
			if f.Source != "custom" || !strings.HasPrefix(name, "skills/") {
				continue
			}
			w, err := zw.Create(name)
			if err != nil {
				return nil, err
			}
			if _, err = io.WriteString(w, f.Content); err != nil {
				return nil, err
			}
		}
		if err = zw.Close(); err != nil {
			return nil, err
		}
		c.w.Header().Set("Content-Type", "application/zip")
		c.w.Header().Set("Content-Disposition", "attachment; filename=\"skills.zip\"")
		_, err = c.w.Write(buf.Bytes())
		return served, err
	})
	s.route("POST /vfs/skills/import", business, s.importSkills)
	s.route("GET /agent/context", business, s.contextInfo)
	s.route("POST /agent/context", business, s.contextInfo)
	s.route("POST /agent/prompt-preview", business, s.contextInfo)
	s.personalRoute("GET /personal/agents/{agent}/skill", s.personalSkill)
}
func (s *Server) importSkills(c *request) (any, error) {
	scope, err := s.scope(c)
	if err != nil {
		return nil, err
	}
	r, h, err := c.FormFile("file")
	if err != nil {
		return nil, invalid("Skills zip file is required")
	}
	defer r.Close()
	zipReader, err := zip.NewReader(r, h.Size)
	if err != nil || len(zipReader.File) > 4096 {
		return nil, invalid("Invalid skills archive")
	}
	files, err := archiveFiles(zipReader, h.Filename)
	if err != nil {
		return nil, err
	}
	err = store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		for p, content := range files {
			if err := writeFile(c.Context(), tx, c.id(), scope, p, content, ""); err != nil {
				return err
			}
		}
		return nil
	})
	return obj{"imported": len(files)}, err
}
func (s *Server) contextInfo(c *request) (any, error) {
	var b struct{ SessionID string }
	if c.ContentLength != 0 {
		if err := c.body(&b); err != nil {
			return nil, err
		}
	}
	scope := "global"
	var j job
	j.Request.Session = b.SessionID
	if b.SessionID != "" {
		ss, err := getSession(c.Context(), s.db, c.id(), b.SessionID)
		if err != nil {
			return nil, err
		}
		scope = "project/" + ss.Project
		j.Workspace = ss.Workspace
		if ss.Runner != "" {
			p, err := getProject(c.Context(), s.db, c.id(), ss.Project)
			if err != nil {
				return nil, err
			}
			r, err := getRunner(c.Context(), s.db, c.id(), ss.Runner)
			if err != nil {
				return nil, err
			}
			j.Request.Instructions = r.Instructions
			for _, t := range r.Tools {
				if t.Name != submitReviewTool.Name && t.Name != dreamTool.Name && slices.Contains(p.Enabled, t.Name) {
					j.Request.Tools = append(j.Request.Tools, t)
				}
			}
		}
	}
	if b.SessionID != "" {
		err := s.db.QueryRowContext(c.Context(), "SELECT agent FROM harness_conversations WHERE owner=$1 AND id=$2", c.id(), b.SessionID).Scan(&j.Agent)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if j.Agent == mainbot {
		chat, err := getConversation(c.Context(), s.db, c.id(), j.Agent, b.SessionID)
		if err != nil {
			return nil, err
		}
		if chat.InternalKind == "dream" || chat.InternalKind == "review" {
			tool, prompt := submitReviewTool, reviewPrompt
			if chat.InternalKind == "dream" {
				tool, prompt = dreamTool, dreamPrompt
			}
			if strings.HasSuffix(c.URL.Path, "prompt-preview") {
				return obj{"systemPrompt": prompt}, nil
			}
			return obj{"tools": []obj{{"name": tool.Name, "description": tool.Description, "parametersSchema": tool.Parameters, "enabled": true, "executionTarget": "server"}}, "skills": []obj{}, "promptFiles": []obj{}}, nil
		}
	}
	var files map[string]file
	var err error
	if j.Agent != "" {
		files, err = s.agentFiles(c.Context(), c.id(), j.Agent)
	} else {
		files, err = s.files(c.Context(), c.id(), scope, true)
	}
	if err != nil {
		return nil, err
	}
	catalog, prompt, err := s.projectPrompt(c.Context(), c.id(), j)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(c.URL.Path, "prompt-preview") {
		return obj{"systemPrompt": prompt, "workspaceRoot": nullableString(j.Workspace)}, nil
	}
	tools := []obj{}
	remote, err := s.mcpCatalog(c.Context(), c.id(), j, false)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(remote)) {
		catalog = append(catalog, remote[name].tool)
	}
	for _, t := range catalog {
		target := "server"
		if slices.ContainsFunc(j.Request.Tools, func(r model.Tool) bool { return r.Name == t.Name }) {
			target = "runner"
		}
		tools = append(tools, obj{"name": t.Name, "description": t.Description, "parametersSchema": t.Parameters, "enabled": true, "executionTarget": target})
	}
	prompts := []obj{}
	if f, ok := files["AGENTS.md"]; ok {
		prompts = append(prompts, obj{"name": "AGENTS.md", "path": f.Path, "exists": true, "mode": f.Source})
	}
	root := os.Getenv("JAGENT_CONFIG_ROOT")
	if root == "" {
		root = "data/server-config"
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return obj{"tools": tools, "skills": manifests(files), "promptFiles": prompts, "workspaceRoot": nullableString(j.Workspace), "configRoot": root}, nil
}
func (s *Server) personalSkill(c *request, p agentProfile) (any, error) {
	path, err := normalized(c.URL.Query().Get("path"))
	if err != nil {
		return nil, err
	}
	files, err := s.agentFiles(c.Context(), c.id(), p.ID)
	if err != nil {
		return nil, err
	}
	f, ok := files[path]
	if !ok {
		return nil, sql.ErrNoRows
	}
	out := agentSkillInfo(f)
	out["content"] = f.Content
	out["revision"] = p.Revision
	return out, nil
}
