package harness

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/mcp"
	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type mcpEntry struct {
	config mcp.Config
	source string
	client *mcp.Client
	// A partial grant can combine eager tools and tools bound to a Skill.
	direct []string
}
type remoteTool struct {
	server, name string
	tool         model.Tool
	client       *mcp.Client
}
type cachedMCP struct {
	digest string
	client *mcp.Client
}

func parseMCP(content string) (map[string]mcp.Config, error) {
	var doc struct {
		Servers map[string]mcp.Config `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(content), &doc); err != nil || doc.Servers == nil {
		return nil, invalid("Expected an mcpServers configuration object")
	}
	for k := range doc.Servers {
		if !toolName.MatchString(k) {
			return nil, invalid("Invalid MCP server name")
		}
	}
	return doc.Servers, nil
}
func (s *Server) mcpConfig(ctx context.Context, owner, scope string) (*string, map[string]mcpEntry, error) {
	out := map[string]mcpEntry{}
	var raw *string
	scopes := []string{scope}
	if strings.HasPrefix(scope, "project/") {
		p, err := getProject(ctx, s.db, owner, strings.TrimPrefix(scope, "project/"))
		if err != nil {
			return nil, nil, err
		}
		if p.Agent == "" {
			scopes = []string{"global", scope}
		}
	} else if strings.HasPrefix(scope, "agent/") {
		scopes = []string{"agent-global", scope}
	}
	for _, current := range scopes {
		var config string
		err := s.db.QueryRowContext(ctx, "SELECT content FROM harness_mcp WHERE owner=$1 AND scope=$2", owner, current).Scan(&config)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		servers, err := parseMCP(config)
		if err != nil {
			return nil, nil, err
		}
		if current == scope {
			raw = &config
		}
		for name, cfg := range servers {
			k := key(owner, current, name)
			digest := store.Hash(jsonString(cfg))
			s.mu.Lock()
			cached := s.mcp[k]
			if cached.digest != digest {
				cached = cachedMCP{digest, mcp.New(cfg)}
				s.mcp[k] = cached
			}
			s.mu.Unlock()
			out[name] = mcpEntry{config: cfg, source: current, client: cached.client}
		}
	}
	return raw, out, nil
}

// Discovery is restricted to active servers. While validating a Skill, contact
// only its dependencies and publish no new bindings until every check passes.
func (s *Server) mcpCatalog(ctx context.Context, owner, session string, resources projectResources, required []toolDependency) (map[string]remoteTool, error) {
	servers := resources.servers
	if len(servers) == 0 {
		return nil, nil
	}
	active := map[string]bool{}
	selected := map[string]bool{}
	validating := len(required) > 0
	if validating {
		for _, dep := range required {
			selected[dep.Server] = true
			for _, tool := range dep.Tools {
				active[dep.Server+"/"+tool] = true
			}
		}
	} else {
		rows, err := s.db.QueryContext(ctx, "SELECT path,digest,bindings FROM harness_skills WHERE owner=$1 AND session=$2", owner, session)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var path, digest, raw string
			var names []string
			if err = rows.Scan(&path, &digest, &raw); err != nil {
				break
			}
			if f, ok := resources.files[path]; !ok || digest != skillDigest(f) {
				continue
			}
			if err = json.Unmarshal([]byte(raw), &names); err != nil {
				break
			}
			for _, n := range names {
				active[n] = true
				server, _, _ := strings.Cut(n, "/")
				selected[server] = true
			}
		}
		rows.Close()
		if err != nil {
			return nil, err
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	catalog := map[string]remoteTool{}
	for name, e := range servers {
		if !e.config.Enabled {
			continue
		}
		if (validating || e.config.Exposure == "on_skill" && len(e.direct) == 0) && !selected[name] {
			continue
		}
		_, tools, err := e.client.Discover(ctx)
		if err != nil {
			continue
		}
		for _, t := range tools {
			eager := !validating && (e.config.Exposure == "eager" || slices.Contains(e.direct, t.Name))
			if !allowsTool(e.config, t.Name) || !eager && !active[name+"/"+t.Name] {
				continue
			}
			modelName := mcp.ModelName(name, t.Name)
			if _, exists := catalog[modelName]; exists {
				return nil, invalid("MCP tool name collision")
			}
			catalog[modelName] = remoteTool{name, t.Name, model.Tool{Name: modelName, Description: t.Description, Parameters: t.Schema}, e.client}
		}
	}
	return catalog, nil
}

// The model may have spent several turns streaming since the catalog was
// built. Never execute against a replaced endpoint or a revoked grant.
func (s *Server) callRemote(ctx context.Context, owner, session string, rt remoteTool, args obj) (json.RawMessage, error) {
	resources, err := s.projectResources(ctx, owner, session)
	if err != nil {
		return nil, err
	}
	entry, ok := resources.servers[rt.server]
	if ok && entry.client == rt.client && allowsTool(entry.config, rt.name) {
		resources.servers = map[string]mcpEntry{rt.server: entry}
		current, err := s.mcpCatalog(ctx, owner, session, resources, nil)
		if err != nil {
			return nil, err
		}
		if tool, ok := current[rt.tool.Name]; ok && tool.name == rt.name {
			return rt.client.Call(ctx, rt.name, args)
		}
	}
	return nil, invalid("MCP tool is no longer available")
}

func skillDigest(f file) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(f.Content))) }
func (s *Server) loadSkill(ctx context.Context, owner, session string, resources projectResources, f file) (any, error) {
	if !strings.HasSuffix(f.Path, "/SKILL.md") {
		return f.Content, nil
	}
	meta, err := parseSkill(f.Content)
	if err != nil {
		return nil, err
	}
	names := []string{}
	if len(meta.Dependencies) > 0 {
		tools, err := s.mcpCatalog(ctx, owner, session, resources, meta.Dependencies)
		if err != nil {
			return nil, err
		}
		for _, dep := range meta.Dependencies {
			for _, n := range dep.Tools {
				remote, ok := tools[mcp.ModelName(dep.Server, n)]
				if !ok || remote.server != dep.Server || remote.name != n {
					return nil, fmt.Errorf("unavailable skill dependency %s/%s", dep.Server, n)
				}
				names = append(names, dep.Server+"/"+n)
			}
		}
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO harness_skills(owner,session,path,digest,bindings) VALUES($1,$2,$3,$4,$5) ON CONFLICT(owner,session,path) DO UPDATE SET digest=excluded.digest,bindings=excluded.bindings`, owner, session, f.Path, skillDigest(f), jsonString(names))
	return f.Content, err
}
func (s *Server) mcpScope(c *request) (string, error) {
	if c.URL.Query().Get("scope") != "agent" {
		return s.scope(c)
	}
	agent, err := getProfile(c.Context(), s.db, c.id(), c.URL.Query().Get("agentId"))
	if err != nil {
		return "", err
	}
	return "agent/" + agent.ID, nil
}

func (s *Server) mcpRoutes() {
	s.route("GET /mcp/config", business, s.mcpView)
	s.route("PUT /mcp/config", business, func(c *request) (any, error) {
		scope, err := s.mcpScope(c)
		if err != nil {
			return nil, err
		}
		var b struct{ Content string }
		if err = c.body(&b); err != nil {
			return nil, err
		}
		if _, err = parseMCP(b.Content); err != nil {
			return nil, err
		}
		_, err = s.db.ExecContext(c.Context(), "INSERT INTO harness_mcp(owner,scope,content) VALUES($1,$2,$3) ON CONFLICT(owner,scope) DO UPDATE SET content=excluded.content", c.id(), scope, b.Content)
		if err != nil {
			return nil, err
		}
		return s.mcpView(c)
	})
	s.route("DELETE /mcp/config", business, func(c *request) (any, error) {
		scope, err := s.mcpScope(c)
		if err != nil {
			return nil, err
		}
		_, err = s.db.ExecContext(c.Context(), "DELETE FROM harness_mcp WHERE owner=$1 AND scope=$2", c.id(), scope)
		if err != nil {
			return nil, err
		}
		return s.mcpView(c)
	})
	for _, method := range []string{"test", "call"} {
		s.route("POST /mcp/"+method, business, func(c *request) (any, error) {
			var b struct {
				Name, ToolName string
				Config         *mcp.Config
				Arguments      obj
			}
			if err := c.body(&b); err != nil {
				return nil, err
			}
			if !toolName.MatchString(b.Name) || b.Config == nil {
				return nil, invalid("MCP server configuration required")
			}
			client := mcp.New(*b.Config)
			if method == "call" {
				raw, err := client.Call(c.Context(), b.ToolName, b.Arguments)
				if err != nil {
					return obj{"success": false, "error": err.Error()}, nil
				}
				return obj{"success": true, "result": raw}, nil
			}
			version, tools, err := client.Discover(c.Context())
			names := []string{}
			for _, t := range tools {
				names = append(names, t.Name)
			}
			o := obj{"success": err == nil, "protocolVersion": version, "tools": names, "toolDetails": tools}
			if err != nil {
				o["error"] = err.Error()
			}
			return o, nil
		})
	}
}
func (s *Server) mcpView(c *request) (any, error) {
	scope, err := s.mcpScope(c)
	if err != nil {
		return nil, err
	}
	raw, entries, err := s.mcpConfig(c.Context(), c.id(), scope)
	if err != nil {
		return nil, err
	}
	var blocks map[resourceBlock]bool
	if id, ok := strings.CutPrefix(scope, "agent/"); ok {
		blocks, err = s.resourceBlocks(c.Context(), c.id(), id)
		if err != nil {
			return nil, err
		}
	}
	servers := []obj{}
	for _, n := range slices.Sorted(maps.Keys(entries)) {
		e := entries[n]
		o := obj{"name": n, "config": e.config, "source": e.source, "overriddenSources": []string{}, "status": "disabled", "tools": []string{}, "availableTools": []string{}, "toolDetails": []any{}}
		if e.config.Enabled && !blocks[resourceBlock{"mcp", n}] {
			version, tools, err := e.client.Discover(c.Context())
			if err != nil {
				o["status"] = "error"
				o["error"] = err.Error()
			} else {
				o["protocolVersion"] = version
				o["toolDetails"] = tools
				o["status"] = "available"
				all, enabled := []string{}, []string{}
				for _, t := range tools {
					all = append(all, t.Name)
					if e.config.Tools == nil || slices.Contains(e.config.Tools, t.Name) {
						enabled = append(enabled, t.Name)
					}
				}
				o["availableTools"] = all
				o["tools"] = enabled
			}
		}
		servers = append(servers, o)
	}
	return obj{"databaseConfig": raw, "servers": servers}, nil
}
