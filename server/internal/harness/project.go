package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type project struct {
	ID        string   `json:"projectId"`
	Agent     string   `json:"ownerAgentId,omitempty"`
	Name      string   `json:"projectName,omitempty"`
	Runner    string   `json:"runnerId,omitempty"`
	Workspace string   `json:"workspace,omitempty"`
	Enabled   []string `json:"enabledTools"`
}

func getProject(ctx context.Context, db reader, owner, id string) (project, error) {
	var p project
	var tools string
	err := db.QueryRowContext(ctx, "SELECT id,agent,name,runner,workspace,tools FROM harness_projects WHERE owner=$1 AND id=$2", owner, id).Scan(&p.ID, &p.Agent, &p.Name, &p.Runner, &p.Workspace, &tools)
	if err == nil {
		err = json.Unmarshal([]byte(tools), &p.Enabled)
	}
	return p, err
}

type session struct {
	ID        string `json:"sessionId"`
	Project   string `json:"projectId"`
	Name      string `json:"projectName"`
	Title     string `json:"title"`
	Agent     string `json:"ownerAgentId,omitempty"`
	Runner    string `json:"runnerId,omitempty"`
	Workspace string `json:"workspacePath,omitempty"`
	Status    string `json:"status"`
	Created   string `json:"createdAt"`
	Updated   string `json:"updatedAt"`
}

func (v session) MarshalJSON() ([]byte, error) {
	return json.Marshal(obj{"sessionId": v.ID, "projectId": v.Project, "projectName": nullableString(v.Name), "title": v.Title, "ownerAgentId": nullableString(v.Agent), "runnerId": nullableString(v.Runner), "workspacePath": nullableString(v.Workspace), "status": v.Status, "metadataJson": nil, "standalone": strings.HasPrefix(v.Project, "personal_"), "createdAt": v.Created, "updatedAt": v.Updated})
}

const sessionsSQL = `SELECT s.id,s.title,s.created_at,s.updated_at,p.id,p.name,p.agent,p.runner,p.workspace FROM harness_sessions s JOIN harness_projects p ON p.id=s.project AND p.owner=s.owner`

func scanSession(row rowScanner) (session, error) {
	var ss session
	var created, updated int64
	err := row.Scan(&ss.ID, &ss.Title, &created, &updated, &ss.Project, &ss.Name, &ss.Agent, &ss.Runner, &ss.Workspace)
	ss.Status = "active"
	ss.Created = stamp(created)
	ss.Updated = stamp(updated)
	return ss, err
}
func getSession(ctx context.Context, db reader, owner, id string) (session, error) {
	return scanSession(db.QueryRowContext(ctx, sessionsSQL+" WHERE s.owner=$1 AND s.id=$2", owner, id))
}
func selection(catalog []model.Tool, choose []string) ([]string, error) {
	names := map[string]bool{}
	out := []string{}
	for _, t := range catalog {
		names[t.Name] = true
		if choose == nil {
			out = append(out, t.Name)
		}
	}
	seen := map[string]bool{}
	for _, n := range choose {
		if !names[n] {
			return nil, fail(400, "INVALID_TOOLS", "Select tools registered by the Runner")
		}
		if !seen[n] {
			out = append(out, n)
			seen[n] = true
		}
	}
	return out, nil
}
func (s *Server) projectRoutes() {
	s.route("POST /sessions", business, s.createSession)
	s.route("GET /sessions", business, func(c *request) (any, error) {
		rows, err := s.db.QueryContext(c.Context(), sessionsSQL+" WHERE s.owner=$1 AND p.agent=$2 AND NOT EXISTS(SELECT 1 FROM harness_conversations c WHERE c.owner=s.owner AND c.id=s.id) ORDER BY s.updated_at DESC,s.id", c.id(), c.URL.Query().Get("ownerAgentId"))
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []session{}
		for rows.Next() {
			ss, err := scanSession(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, ss)
		}
		return out, rows.Err()
	})
	s.route("POST /sessions/detail", business, func(c *request) (any, error) {
		var b struct{ SessionID string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		ss, err := getSession(c.Context(), s.db, c.id(), b.SessionID)
		if err != nil {
			return nil, err
		}
		events, _, err := s.events(c.Context(), c.id(), ss.ID, "", 0)
		return obj{"session": ss, "events": events, "latestUsage": nil}, err
	})
	s.route("POST /sessions/rename", business, func(c *request) (any, error) {
		var b struct{ SessionID, Title string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		b.Title = strings.TrimSpace(b.Title)
		if b.Title == "" {
			return nil, invalid("title is required")
		}
		if _, err := s.db.ExecContext(c.Context(), "UPDATE harness_sessions SET title=$1,updated_at=$2 WHERE owner=$3 AND id=$4", b.Title, now(), c.id(), b.SessionID); err != nil {
			return nil, err
		}
		return getSession(c.Context(), s.db, c.id(), b.SessionID)
	})
	s.route("POST /sessions/delete", business, func(c *request) (any, error) {
		var b struct{ SessionID string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		err := s.deleteSession(c.Context(), c.id(), b.SessionID, "")
		return nil, err
	})
	s.route("GET /runners/projects/{id}", business, func(c *request) (any, error) { return getProject(c.Context(), s.db, c.id(), c.PathValue("id")) })
	s.route("PUT /runners/projects/{id}/tools", business, func(c *request) (any, error) {
		p, err := getProject(c.Context(), s.db, c.id(), c.PathValue("id"))
		if err != nil {
			return nil, err
		}
		var b struct{ EnabledTools []string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		r, err := getRunner(c.Context(), s.db, c.id(), p.Runner)
		if err != nil {
			return nil, err
		}
		p.Enabled, err = selection(r.Tools, b.EnabledTools)
		if err != nil {
			return nil, err
		}
		_, err = s.db.ExecContext(c.Context(), "UPDATE harness_projects SET tools=$1 WHERE owner=$2 AND id=$3", jsonString(p.Enabled), c.id(), p.ID)
		return p, err
	})
}
func (s *Server) createSession(c *request) (any, error) {
	var b sessionOptions
	if c.ContentLength != 0 {
		if err := c.body(&b); err != nil {
			return nil, err
		}
	}
	return s.newProjectSession(c.Context(), c.id(), c.URL.Query().Get("ownerAgentId"), b)
}

type sessionOptions struct {
	Title, ProjectID, ProjectName, RunnerID, WorkspacePath string
	EnabledTools                                           []string
}

func (s *Server) newProjectSession(ctx context.Context, owner, agent string, b sessionOptions) (session, error) {
	if agent != "" && !identifier.MatchString(agent) {
		return session{}, invalid("Invalid Agent ID")
	}
	if b.ProjectID == "" {
		b.ProjectID = store.Secret("project_")
	}
	if !identifier.MatchString(b.ProjectID) {
		return session{}, invalid("Invalid project ID")
	}
	id := store.Secret("ses_")
	if strings.TrimSpace(b.Title) == "" {
		b.Title = "New chat"
	}
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, err := getProject(ctx, tx, owner, b.ProjectID)
		if errors.Is(err, sql.ErrNoRows) {
			p = project{ID: b.ProjectID, Name: b.ProjectName, Runner: b.RunnerID, Agent: agent, Workspace: strings.TrimSpace(b.WorkspacePath), Enabled: []string{}}
			if p.Runner != "" {
				r, err := getRunner(ctx, tx, owner, p.Runner)
				if err != nil {
					return err
				}
				if r.Hidden || !r.Online {
					return fail(409, "RUNNER_OFFLINE", "Runner is unavailable")
				}
				if !r.Workspaces {
					p.Workspace = ""
				} else if p.Workspace == "" && r.Root != "" {
					base := strings.TrimRight(strings.ReplaceAll(r.Root, "\\", "/"), "/")
					if agent == "" {
						p.Workspace = base + "/user/" + p.ID
					} else {
						p.Workspace = base + "/agents/" + agent + "/" + p.ID
					}
				}
				if r.Workspaces && (p.Workspace == "" || len(p.Workspace) > 2048) {
					return invalid("Select a workspace on the Runner")
				}
				p.Enabled, err = selection(r.Tools, b.EnabledTools)
				if err != nil {
					return err
				}
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO harness_projects(owner,id,agent,name,runner,workspace,tools) VALUES($1,$2,$3,$4,$5,$6,$7)", owner, p.ID, p.Agent, p.Name, p.Runner, p.Workspace, jsonString(p.Enabled))
		}
		if err != nil {
			return err
		}
		if agent != p.Agent || b.RunnerID != "" && b.RunnerID != p.Runner {
			return fail(409, "PROJECT_RUNNER", "Project ownership or Runner differs")
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO harness_sessions(owner,id,project,title,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$5)", owner, id, p.ID, b.Title, now())
		return err
	})
	if err != nil {
		return session{}, err
	}
	return getSession(ctx, s.db, owner, id)
}

func (s *Server) deleteSession(ctx context.Context, owner, session, expectedAgent string) error {
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := getSession(ctx, tx, owner, session); err != nil {
			return err
		}
		var agent string
		err := tx.QueryRowContext(ctx, "SELECT agent FROM harness_conversations WHERE owner=$1 AND id=$2", owner, session).Scan(&agent)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if agent != "" {
			if expectedAgent != agent {
				return invalid("Use the owning Agent conversation endpoint")
			}
			var busy bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_inbox WHERE owner=$1 AND session=$2 AND status IN ('RUNNING','WAITING_REPAIR'))", owner, session).Scan(&busy); err != nil {
				return err
			}
			if busy {
				return fail(409, "AGENT_BUSY", "Wait for the current turn to finish")
			}
		} else if expectedAgent != "" {
			return sql.ErrNoRows
		}
		var active bool
		var repairing bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_context_recoveries WHERE owner=$1 AND chat=$2)", owner, session).Scan(&repairing); err != nil {
			return err
		}
		var reviewing bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_inbox WHERE owner=$1 AND session=$2 AND source IN ('KNOWLEDGE_REVIEW','WIKI_DREAM') AND status IN ('PENDING','RUNNING'))", owner, session).Scan(&reviewing); err != nil {
			return err
		}
		if reviewing {
			return fail(409, "RUN_ACTIVE", "Session is handling a learning task")
		}
		if repairing {
			return fail(409, "RUN_ACTIVE", "Session is handling a context recovery")
		}
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_runs WHERE owner=$1 AND session=$2 AND phase IN ('QUEUED','CLAIMED','RUNNING'))", owner, session).Scan(&active); err != nil {
			return err
		}
		if active {
			return fail(409, "RUN_ACTIVE", "Stop the active run first")
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM harness_inputs WHERE owner=$1 AND run IN (SELECT id FROM harness_runs WHERE owner=$1 AND session=$2)", owner, session); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM harness_closed_inputs WHERE owner=$1 AND run IN (SELECT id FROM harness_runs WHERE owner=$1 AND session=$2)", owner, session); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM harness_selected_images WHERE owner=$1 AND run IN (SELECT id FROM harness_runs WHERE owner=$1 AND session=$2)", owner, session); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM harness_message_meta WHERE owner=$1 AND id IN (SELECT id FROM harness_messages WHERE owner=$1 AND session=$2)", owner, session); err != nil {
			return err
		}
		for _, table := range []string{"harness_reply_target", "harness_run_models"} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE owner=$1 AND id IN (SELECT id FROM harness_runs WHERE owner=$1 AND session=$2)", owner, session); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM harness_chat_origins WHERE owner=$1 AND id=$2", owner, session); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM harness_conversations WHERE owner=$1 AND id=$2", owner, session); err != nil {
			return err
		}
		for _, table := range []string{"harness_review_chats", "harness_work_links", "harness_problems", "harness_event_cursor", "harness_transcripts", "harness_message_images", "harness_messages", "harness_inbox", "harness_project_resources", "harness_skills", "harness_compactions", "harness_events", "harness_runs"} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE owner=$1 AND session=$2", owner, session); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM harness_sessions WHERE owner=$1 AND id=$2", owner, session)
		return err
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(outputDir(owner, session))
}
