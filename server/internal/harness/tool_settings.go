package harness

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

func (s *Server) skillSetting(ctx context.Context, owner string) (configured, enabled bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT skill FROM harness_tool_settings WHERE owner=$1", owner).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, true, nil
	}
	return true, enabled, err
}
func skillDescription(enabled bool) obj {
	return obj{"name": skillTool.Name, "description": skillTool.Description, "parametersSchema": skillTool.Parameters, "executionTarget": "server", "enabled": enabled}
}
func (s *Server) toolRoutes() {
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		s.route(method+" /tools/config", business, func(c *request) (any, error) {
			ctx := c.Context()
			switch method {
			case "PUT":
				var b struct {
					Enabled []string `json:"enabledTools"`
				}
				if err := c.body(&b); err != nil {
					return nil, err
				}
				if b.Enabled == nil {
					return nil, invalid("enabledTools is required")
				}
				for _, n := range b.Enabled {
					if strings.TrimSpace(n) != skillTool.Name {
						return nil, invalid("Unknown built-in tool")
					}
				}
				if _, err := s.db.ExecContext(ctx, "INSERT INTO harness_tool_settings(owner,skill) VALUES($1,$2) ON CONFLICT(owner) DO UPDATE SET skill=excluded.skill", c.id(), len(b.Enabled) > 0); err != nil {
					return nil, err
				}
			case "DELETE":
				if _, err := s.db.ExecContext(ctx, "DELETE FROM harness_tool_settings WHERE owner=$1", c.id()); err != nil {
					return nil, err
				}
			}
			configured, enabled, err := s.skillSetting(ctx, c.id())
			names := []string{}
			if enabled {
				names = append(names, skillTool.Name)
			}
			return obj{"configured": configured, "enabledTools": names, "tools": []obj{skillDescription(enabled)}}, err
		})
	}
	s.route("GET /tools", business, func(c *request) (any, error) {
		_, enabled, err := s.skillSetting(c.Context(), c.id())
		out := []obj{}
		if enabled {
			out = append(out, skillDescription(true))
		}
		return out, err
	})
	s.route("POST /tools/call", business, func(c *request) (any, error) {
		var b struct {
			SessionID, ToolName string
			Arguments           obj
		}
		if err := c.body(&b); err != nil {
			return nil, err
		}
		_, enabled, err := s.skillSetting(c.Context(), c.id())
		if err != nil {
			return nil, err
		}
		if !enabled || b.ToolName != skillTool.Name {
			return nil, invalid("Built-in tool not found")
		}
		j := job{Request: submission{Session: b.SessionID}}
		value, err := s.serverTool(c.Context(), c.id(), j, call{Name: b.ToolName, Arguments: b.Arguments})
		return obj{"result": value}, err
	})
}
func (s *Server) taskExecutions(c *request, p agentProfile) (any, error) {
	ctx := c.Context()
	id := c.PathValue("task")
	var exists bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_tasks WHERE owner=$1 AND agent=$2 AND id=$3)", c.id(), p.ID, id).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, sql.ErrNoRows
	}
	rows, err := s.db.QueryContext(ctx, "SELECT body,status,answer,error FROM harness_inbox WHERE owner=$1 AND agent=$2 AND source='PROJECT' ORDER BY created,id", c.id(), p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []receipt{}
	for rows.Next() {
		r, err := scanReceipt(rows)
		if err != nil {
			return nil, err
		}
		if r.Task == id {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}
