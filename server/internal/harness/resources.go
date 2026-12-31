package harness

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"mime"
	"path"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/mcp"
	"gopkg.in/yaml.v3"
)

// The catalog contains descriptions for planning. Only the Project runtime
// materializes selected files and connects to remote tools.
var codingSkills = bundledSkills("builtin/coding/")
var personalSkills = bundledSkills("builtin/personal/")

func bundledSkills(root string) map[string]file {
	files := map[string]file{}
	err := fs.WalkDir(bundled, strings.TrimSuffix(root, "/"), func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := bundled.ReadFile(name)
		if err != nil {
			return err
		}
		p := strings.TrimPrefix(name, root)
		files[p] = file{Path: p, Content: string(data), Media: mime.TypeByExtension(path.Ext(p)), Source: "builtin"}
		return nil
	})
	if err != nil {
		panic(err)
	}
	return files
}

type toolDependency struct {
	Server string   `json:"server" yaml:"server"`
	Tools  []string `json:"tools" yaml:"tools"`
}
type skillHeader struct {
	Description  string           `yaml:"description"`
	RequiresBash bool             `yaml:"requires_bash"`
	Skills       []string         `yaml:"skill_dependencies"`
	Dependencies []toolDependency `yaml:"tool_dependencies"`
}

func parseSkill(content string) (skillHeader, error) {
	var meta skillHeader
	if front, ok := strings.CutPrefix(strings.ReplaceAll(content, "\r\n", "\n"), "---\n"); ok {
		header, _, found := strings.Cut(front, "\n---")
		if !found || yaml.Unmarshal([]byte(header), &meta) != nil {
			return meta, invalid("Invalid skill frontmatter")
		}
	} else if heading, ok := strings.CutPrefix(strings.TrimSpace(content), "# "); ok {
		title, _, _ := strings.Cut(heading, "\n")
		meta.Description = boundedText(strings.TrimSpace(title), 256)
	}
	for _, dep := range meta.Dependencies {
		if !toolName.MatchString(dep.Server) || len(dep.Tools) == 0 {
			return meta, invalid("Invalid skill dependency")
		}
		for _, name := range dep.Tools {
			if name == "" || name == "*" {
				return meta, invalid("Specify exact MCP tool names")
			}
		}
	}
	return meta, nil
}
func skillName(path string) string {
	root, ok := strings.CutPrefix(path, "skills/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(root, "/")
	return name
}

type resourceBlock struct{ Kind, Name string }
type resourceCatalog struct {
	files   map[string]file
	headers map[string]skillHeader
	servers map[string]mcpEntry
	blocked map[resourceBlock]bool
}

func (s *Server) resourceBlocks(ctx context.Context, owner, agent string) (map[resourceBlock]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kind,name FROM harness_resource_blocks WHERE owner=$1 AND agent=$2", owner, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[resourceBlock]bool{}
	for rows.Next() {
		var b resourceBlock
		if err := rows.Scan(&b.Kind, &b.Name); err != nil {
			return nil, err
		}
		out[b] = true
	}
	return out, rows.Err()
}

func (s *Server) resourceCatalog(ctx context.Context, owner, agent string) (resourceCatalog, error) {
	// Planning and settings only need manifests, even for large script bundles.
	return s.loadCatalog(ctx, owner, agent, true)
}

func (s *Server) loadCatalog(ctx context.Context, owner, agent string, manifestsOnly bool) (resourceCatalog, error) {
	var r resourceCatalog
	var err error
	r.files, err = s.agentFiles(ctx, owner, agent, manifestsOnly)
	if err != nil {
		return r, err
	}
	r.headers = map[string]skillHeader{}
	for path, f := range r.files {
		name := skillName(path)
		if name != "" && path == "skills/"+name+"/SKILL.md" {
			if meta, err := parseSkill(f.Content); err == nil {
				r.headers[name] = meta
			}
		}
	}
	r.blocked, err = s.resourceBlocks(ctx, owner, agent)
	if err != nil {
		return r, err
	}
	_, r.servers, err = s.mcpConfig(ctx, owner, "agent/"+agent)
	return r, err
}
func (r resourceCatalog) handbook(name string) bool {
	p := "skills/" + name + "/SKILL.md"
	_, ok := personalSkills[p]
	return ok && r.files[p].Source == "builtin"
}
func (r resourceCatalog) server(name string) (mcpEntry, bool) {
	e, ok := r.servers[name]
	return e, ok && e.config.Enabled && (e.config.Tools == nil || len(e.config.Tools) > 0) && !r.blocked[resourceBlock{"mcp", name}]
}
func allowsTool(cfg mcp.Config, name string) bool {
	return cfg.Tools == nil || slices.Contains(cfg.Tools, name)
}

// Resolve the whole dependency graph before exposing anything. A disabled
// dependency hides the parent as well, including its name in dependency lists.
func (r resourceCatalog) resolve(names []string) (map[string]bool, error) {
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		if done, ok := seen[name]; ok {
			if !done {
				return invalid("Cyclic skill dependency")
			}
			return nil
		}
		meta, ok := r.headers[name]
		if !ok || r.blocked[resourceBlock{"skill", name}] || r.handbook(name) {
			return invalid("Skill unavailable for this Agent")
		}
		seen[name] = false
		for _, child := range meta.Skills {
			if err := visit(child); err != nil {
				return err
			}
		}
		for _, dep := range meta.Dependencies {
			e, ok := r.server(dep.Server)
			if !ok {
				return invalid("Required MCP server unavailable")
			}
			for _, tool := range dep.Tools {
				if !allowsTool(e.config, tool) {
					return invalid("Required MCP tool unavailable")
				}
			}
		}
		seen[name] = true
		return nil
	}
	for _, name := range names {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return seen, nil
}

func (r resourceCatalog) visible(name string) bool {
	if r.handbook(name) {
		_, ok := r.headers[name]
		return ok && !r.blocked[resourceBlock{"skill", name}]
	}
	_, err := r.resolve([]string{name})
	return err == nil
}

type catalogView int

const (
	dispatchCatalog catalogView = iota
	settingsCatalog
	mcpListCatalog
)

func (r resourceCatalog) view(mode catalogView) obj {
	settings := mode == settingsCatalog
	skills, servers := []obj{}, []obj{}
	for _, path := range slices.Sorted(maps.Keys(r.files)) {
		name := skillName(path)
		if name == "" || path != "skills/"+name+"/SKILL.md" {
			continue
		}
		meta := r.headers[name]
		available := r.visible(name)
		if !settings && !available {
			continue
		}
		item := obj{"name": name, "description": boundedText(meta.Description, 1024), "scope": r.files[path].Source}
		if r.handbook(name) {
			item["handbook"] = true
		}
		if len(meta.Skills) > 0 {
			item["requiresSkills"] = meta.Skills
		}
		if len(meta.Dependencies) > 0 {
			item["requiresMcp"] = meta.Dependencies
		}
		if settings {
			item["enabled"] = !r.blocked[resourceBlock{"skill", name}]
			item["available"] = available
		}
		skills = append(skills, item)
	}
	for _, name := range slices.Sorted(maps.Keys(r.servers)) {
		e, available := r.server(name)
		if !settings && !available {
			continue
		}
		cfg := e.config
		item := obj{"name": name, "description": boundedText(cfg.Description, 1024), "exposure": cfg.Exposure}
		if cfg.Tools != nil {
			item["tools"] = cfg.Tools
		}
		if mode == mcpListCatalog && cfg.Exposure == "eager" {
			details := []obj{}
			for _, t := range e.client.KnownTools() {
				if allowsTool(cfg, t.Name) {
					details = append(details, obj{"name": t.Name, "description": boundedText(t.Description, 192)})
					if len(details) >= 24 {
						break
					}
				}
			}
			if len(details) > 0 {
				item["knownTools"] = details
			}
		}
		if settings {
			item["enabled"] = !r.blocked[resourceBlock{"mcp", name}]
			item["available"] = available
		}
		servers = append(servers, item)
	}
	return obj{"skills": skills, "mcpServers": servers}
}

func (s *Server) resourceRoutes() {
	const endpoint = "/personal/agents/{agent}/resources"
	s.personalRoute("GET "+endpoint, func(c *request, p agentProfile) (any, error) {
		r, err := s.resourceCatalog(c.Context(), c.id(), p.ID)
		if err != nil {
			return nil, err
		}
		return r.view(settingsCatalog), nil
	})
	s.personalRoute("PUT "+endpoint, func(c *request, p agentProfile) (any, error) {
		var b struct {
			Kind, Name string
			Enabled    *bool
		}
		if err := c.body(&b); err != nil {
			return nil, err
		}
		r, err := s.resourceCatalog(c.Context(), c.id(), p.ID)
		if err != nil {
			return nil, err
		}
		_, skill := r.files["skills/"+b.Name+"/SKILL.md"]
		_, server := r.servers[b.Name]
		if b.Enabled == nil || !(b.Kind == "skill" && skill || b.Kind == "mcp" && server) {
			return nil, invalid("Choose a resource from this Agent's catalog")
		}
		q := "INSERT INTO harness_resource_blocks(owner,agent,kind,name) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING"
		if *b.Enabled {
			q = "DELETE FROM harness_resource_blocks WHERE owner=$1 AND agent=$2 AND kind=$3 AND name=$4"
		}
		if _, err = s.db.ExecContext(c.Context(), q, c.id(), p.ID, b.Kind, b.Name); err != nil {
			return nil, err
		}
		r.blocked[resourceBlock{b.Kind, b.Name}] = !*b.Enabled
		return r.view(settingsCatalog), nil
	})
}

func checkSkillEdit(ctx context.Context, tx *sql.Tx, owner, agent, path string) error {
	var one int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM harness_resource_blocks WHERE owner=$1 AND agent=$2 AND kind='skill' AND name=$3", owner, agent, skillName(path)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return invalid("Skill unavailable for this Agent")
}

// Management reads can inspect enabled files, but cannot activate a Skill.
func (s *Server) visibleAgentFiles(ctx context.Context, owner, agent string) (map[string]file, error) {
	r, err := s.loadCatalog(ctx, owner, agent, false)
	if err != nil {
		return nil, err
	}
	visible := map[string]bool{}
	for name := range r.headers {
		visible[name] = r.visible(name)
	}
	maps.DeleteFunc(r.files, func(path string, f file) bool { return !visible[skillName(path)] })
	return r.files, nil
}
