package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// Agents may register a new server but never retrieve or replace connection
// credentials. Users manage headers and existing endpoints in the Console.
func (s *Server) agentMCP(ctx context.Context, owner, agent string, args obj) (any, error) {
	catalog, err := s.resourceCatalog(ctx, owner, agent)
	if err != nil {
		return nil, err
	}
	if str(args, "action") == "list" {
		return catalog.view(mcpListCatalog)["mcpServers"], nil
	}
	name := str(args, "name")
	description := strings.TrimSpace(str(args, "description"))
	endpoint, err := url.Parse(str(args, "url"))
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || strings.ContainsAny(str(args, "url"), "$\r\n") || !toolName.MatchString(name) || description == "" || len(description) > 1024 {
		return nil, invalid("Provide a server name, description and endpoint without credentials, variables or query parameters")
	}
	if _, exists := catalog.servers[name]; exists {
		return nil, invalid("Choose a new MCP server name")
	}
	cfg := obj{"url": endpoint.String(), "description": description}
	for _, k := range []string{"exposure", "enabledTools"} {
		if value, ok := args[k]; ok {
			cfg[k] = value
		}
	}
	scope := "agent/" + agent
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var raw string
		if _, err := tx.ExecContext(ctx, "UPDATE harness_agents SET revision=revision WHERE owner=$1 AND id=$2", owner, agent); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, "SELECT content FROM harness_mcp WHERE owner=$1 AND scope=$2", owner, scope).Scan(&raw)
		doc := struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}{map[string]json.RawMessage{}}
		if err == nil {
			if err = json.Unmarshal([]byte(raw), &doc); err != nil {
				return err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, exists := doc.Servers[name]; exists {
			return invalid("Choose a new MCP server name")
		}
		doc.Servers[name] = json.RawMessage(jsonString(cfg))
		raw = jsonString(doc)
		if _, err = parseMCP(owner, raw); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO harness_mcp(owner,scope,content) VALUES($1,$2,$3) ON CONFLICT(owner,scope) DO UPDATE SET content=excluded.content", owner, scope, raw)
		return err
	})
	return obj{"name": name}, err
}
