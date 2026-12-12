package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

// A dispatch replaces the Agent-selected resources for one Project chat.
// Store references only. A user can disable a resource even after dispatch.
type projectSelection struct {
	Skills  []string `json:"skills,omitempty"`
	Servers []string `json:"mcpServers,omitempty"`
	Tools   []string `json:"mcpTools,omitempty"`
}

func (v projectSelection) empty() bool { return len(v.Skills)+len(v.Servers)+len(v.Tools) == 0 }

func (s *Server) planResources(ctx context.Context, owner string, ss session, args obj) (projectSelection, error) {
	var v projectSelection
	if err := json.Unmarshal([]byte(jsonString(args)), &v); err != nil {
		return v, invalid("Expected arrays of Skill names, MCP servers or server/tool names")
	}
	if v.empty() {
		return v, nil
	}
	catalog, err := s.resourceCatalog(ctx, owner, ss.Agent)
	if err != nil {
		return v, err
	}
	selected, err := catalog.selectResources(v, true)
	if err != nil {
		return v, err
	}
	if len(v.Skills) > 0 {
		_, enabled, err := s.skillSetting(ctx, owner)
		if err != nil {
			return v, err
		}
		if !enabled {
			return v, invalid("The Project skill tool is disabled")
		}
		p, err := getProject(ctx, s.db, owner, ss.Project)
		if err != nil {
			return v, err
		}
		for _, f := range selected.files {
			if f.Source == "builtin" && !slices.Contains(p.Enabled, "bash") {
				return v, invalid("The selected system Skill requires bash in this Project")
			}
		}
	}
	return v, nil
}

func saveSelection(ctx context.Context, tx *sql.Tx, owner string, ss session, v projectSelection) error {
	var previous string
	err := tx.QueryRowContext(ctx, "SELECT selection FROM harness_project_resources WHERE owner=$1 AND session=$2", owner, ss.ID).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	raw := jsonString(v)
	if previous == raw || previous == "" && v.empty() {
		return nil
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM harness_skills WHERE owner=$1 AND session=$2", owner, ss.ID); err != nil {
		return err
	}
	if v.empty() {
		_, err = tx.ExecContext(ctx, "DELETE FROM harness_project_resources WHERE owner=$1 AND session=$2", owner, ss.ID)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO harness_project_resources(owner,session,agent,selection) VALUES($1,$2,$3,$4)
   ON CONFLICT(owner,session) DO UPDATE SET selection=excluded.selection,agent=excluded.agent`, owner, ss.ID, ss.Agent, raw)
	}
	return err
}

type projectResources struct {
	files   map[string]file
	servers map[string]mcpEntry
}

// Strict validation rejects an invalid send before it queues work. On later
// turns, revoked items disappear without disrupting unrelated work.
func (r resourceCatalog) selectResources(v projectSelection, strict bool) (projectResources, error) {
	out := projectResources{files: map[string]file{}, servers: map[string]mcpEntry{}}
	allowed := map[string][]string{}
	skills := map[string]bool{}
	for _, name := range v.Skills {
		resolved, err := r.resolve([]string{name})
		if err != nil && strict {
			return out, err
		}
		maps.Copy(skills, resolved)
	}
	for path, f := range r.files {
		if skills[skillName(path)] {
			if f.Source == "custom" {
				f.Source = "agent"
			}
			out.files[path] = f
		}
	}
	for name := range skills {
		for _, dep := range r.headers[name].Dependencies {
			allowed[dep.Server] = append(allowed[dep.Server], dep.Tools...)
		}
	}
	direct := map[string][]string{}
	for _, pair := range v.Tools {
		name, tool, ok := strings.Cut(pair, "/")
		e, available := r.server(name)
		if !ok || tool == "" || tool == "*" || !available || e.config.Exposure == "on_skill" || !allowsTool(e.config, tool) {
			if strict {
				return out, invalid("Select an available eager MCP tool as server/tool")
			}
			continue
		}
		direct[name] = append(direct[name], tool)
		allowed[name] = append(allowed[name], tool)
	}
	for name, tools := range allowed {
		e, _ := r.server(name)
		e.config.Exposure = "on_skill"
		e.direct = direct[name]
		e.config.Tools = tools
		out.servers[name] = e
	}
	for _, name := range v.Servers {
		e, available := r.server(name)
		if !available || e.config.Exposure == "on_skill" {
			if strict {
				return out, invalid("Select an available eager MCP server. Linked servers require their Skill")
			}
			continue
		}
		out.servers[name] = e
	}
	return out, nil
}

func (s *Server) projectResources(ctx context.Context, owner, id string) (projectResources, error) {
	var out projectResources
	scope := "global"
	var ss session
	var err error
	if id != "" {
		ss, err = getSession(ctx, s.db, owner, id)
		if err != nil {
			return out, err
		}
		scope = "project/" + ss.Project
	}
	out.files, err = s.files(ctx, owner, scope, ss.Agent == "")
	if err != nil {
		return out, err
	}
	_, enabled, err := s.skillSetting(ctx, owner)
	if err != nil {
		return out, err
	}
	if !enabled {
		maps.DeleteFunc(out.files, func(path string, _ file) bool { return skillName(path) != "" })
	}
	_, out.servers, err = s.mcpConfig(ctx, owner, scope)
	if err != nil || ss.Agent == "" {
		return out, err
	}
	var raw string
	err = s.db.QueryRowContext(ctx, "SELECT selection FROM harness_project_resources WHERE owner=$1 AND session=$2 AND agent=$3", owner, id, ss.Agent).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var selection projectSelection
	if err = json.Unmarshal([]byte(raw), &selection); err != nil {
		return out, err
	}
	catalog, err := s.resourceCatalog(ctx, owner, ss.Agent)
	if err != nil {
		return out, err
	}
	if !enabled {
		selection.Skills = nil
	}
	if len(selection.Skills) > 0 {
		p, err := getProject(ctx, s.db, owner, ss.Project)
		if err != nil {
			return out, err
		}
		if !slices.Contains(p.Enabled, "bash") {
			for name := range catalog.headers {
				if catalog.files["skills/"+name+"/SKILL.md"].Source == "builtin" {
					delete(catalog.headers, name)
				}
			}
		}
	}
	granted, err := catalog.selectResources(selection, false)
	if err != nil {
		return out, err
	}
	// Explicit Project settings take precedence over an Agent's selection.
	for path, f := range granted.files {
		if out.files["skills/"+skillName(path)+"/SKILL.md"].Source != "custom" {
			if _, exists := out.files[path]; !exists {
				out.files[path] = f
			}
		}
	}
	for name, e := range granted.servers {
		if _, local := out.servers[name]; !local {
			out.servers[name] = e
		}
	}
	return out, nil
}
