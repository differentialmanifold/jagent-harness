package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/differentialmanifold/jagent-harness/server/internal/wiki"
)

const mainbot = "agent_mainbot"

type agentProfile struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Instructions string   `json:"instructions"`
	Memory       string   `json:"memory"`
	Runner       string   `json:"runnerId,omitempty"`
	Workspace    string   `json:"workspacePath,omitempty"`
	Source       string   `json:"sourceWorkspace,omitempty"`
	Version      string   `json:"sourceVersion,omitempty"`
	RevisionID   string   `json:"sourceRevision,omitempty"`
	Enabled      bool     `json:"enabled"`
	Disabled     []string `json:"disabledTools"`
	Revision     int      `json:"revision"`
}
type conversation struct {
	InternalKind     string   `json:"internalKind,omitempty"`
	RequesterAgent   *string  `json:"requesterAgentId"`
	RequesterSession *string  `json:"requesterSessionId"`
	RequesterTask    *string  `json:"requesterTaskId"`
	RequesterModel   *string  `json:"requesterModelId"`
	RequesterReply   obj      `json:"requesterReplyTo"`
	DelegationChain  []string `json:"delegationChain"`
	ID               string   `json:"sessionId"`
	Agent            string   `json:"agentId"`
	Title            string   `json:"title"`
	Created          int64    `json:"createdAt"`
	Running          bool     `json:"running"`
	Failed           bool     `json:"latestTurnFailed"`
}
type receipt struct {
	ReviewOutcome    string          `json:"reviewOutcome,omitempty"`
	Review           *reviewEvidence `json:"reviewEvidence,omitempty"`
	Parent           string          `json:"-"`
	ReplyTo          obj             `json:"replyTo,omitempty"`
	DreamDay         string          `json:"dreamDay,omitempty"`
	Delivered        bool            `json:"delivered"`
	DeliveryError    string          `json:"deliveryError,omitempty"`
	DeliveryAttempts int             `json:"deliveryAttempts"`
	ID               string          `json:"id"`
	Session          string          `json:"sessionId"`
	Agent            string          `json:"agentId"`
	Text             string          `json:"text"`
	Source           string          `json:"source"`
	Sender           string          `json:"senderId,omitempty"`
	Model            string          `json:"modelId,omitempty"`
	Run              string          `json:"runId"`
	Status           string          `json:"status"`
	Answer           string          `json:"answer"`
	Error            string          `json:"error"`
	Images           []imageRef      `json:"images,omitempty"`
	Created          int64           `json:"createdAt"`
	ProjectRun       string          `json:"projectRunId,omitempty"`
	Task             string          `json:"taskId,omitempty"`

	// Present only for automatic repairs of a rejected local input estimate.
	RepairBytesRemaining *int `json:"repairBytesRemaining,omitempty"`
}

func (s *Server) ensureMain(ctx context.Context, owner string) error {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		p := agentProfile{ID: mainbot, Name: "mainbot", Description: "Your primary assistant for everyday work and JAgentHarness support.", Disabled: []string{}, Revision: 1, Enabled: true}
		res, err := tx.ExecContext(ctx, "INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES($1,$2,1,$3,true) ON CONFLICT DO NOTHING", owner, p.ID, jsonString(p))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		_, err = newConversation(ctx, tx, owner, p.ID, "Chat 1")
		return err
	})
}
func getProfile(ctx context.Context, db reader, owner, id string) (agentProfile, error) {
	var p agentProfile
	var raw string
	var bound sql.NullString
	err := db.QueryRowContext(ctx, `SELECT a.profile,m.runner_id FROM harness_agents a LEFT JOIN harness_mainbot m ON m.owner=a.owner AND a.id='agent_mainbot' WHERE a.owner=$1 AND a.id=$2`, owner, id).Scan(&raw, &bound)
	if err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(raw), &p)
	if bound.Valid {
		p.Runner = bound.String
	}
	return p, err
}
func saveAgent(ctx context.Context, tx *sql.Tx, owner string, p *agentProfile) error {
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 128 || len(p.Description) > 4000 {
		return invalid("Invalid Agent profile")
	}
	if len([]rune(p.Instructions)) > 16000 || len(p.Disabled) > 100 {
		return invalid("Agent profile exceeds limits")
	}
	for _, name := range p.Disabled {
		if len(name) > 128 || !identifier.MatchString(name) {
			return invalid("Invalid disabled tool name")
		}
	}
	old := p.Revision
	p.Revision++
	stored := *p
	stored.Memory = ""
	res, err := tx.ExecContext(ctx, `INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES($1,$2,$3,$4,$5) ON CONFLICT(owner,id) DO UPDATE SET revision=excluded.revision,profile=excluded.profile,enabled=excluded.enabled WHERE harness_agents.revision=excluded.revision-1`, owner, p.ID, p.Revision, jsonString(stored), p.Enabled)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if n == 0 {
		p.Revision = old
		return fail(409, "REVISION_CONFLICT", "Reload the Agent profile before editing")
	}
	return err
}

// Pausing the profile blocks future claims and stops active personal conversations.
// Delegated project runs belong to their own sessions.
func (s *Server) updateAgent(ctx context.Context, owner string, p *agentProfile, memory *string) error {
	var runs []string
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if memory != nil {
			if err := lockWiki(ctx, tx, owner); err != nil {
				return err
			}
		}
		if err := saveAgent(ctx, tx, owner, p); err != nil {
			return err
		}
		if memory != nil {
			if err := replaceWikiText(ctx, tx, owner, p.ID, *memory); err != nil {
				return err
			}
			p.Memory = *memory
		}
		if p.Enabled {
			return nil
		}
		rows, err := tx.QueryContext(ctx, "SELECT run FROM harness_inbox WHERE owner=$1 AND agent=$2 AND status IN ('RUNNING','WAITING_REPAIR')", owner, p.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			runs = append(runs, id)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE harness_runs SET cancelled=true WHERE owner=$1 AND phase='RUNNING' AND id IN (SELECT run FROM harness_inbox WHERE owner=$1 AND agent=$2 AND status IN ('RUNNING','WAITING_REPAIR'))", owner, p.ID)
		return err
	})
	if err == nil {
		s.mu.Lock()
		for _, run := range runs {
			if cancel := s.running[key(owner, "run", run)]; cancel != nil {
				cancel()
			}
		}
		s.mu.Unlock()
		s.signal("personal-work")
	}
	return err
}

func newConversation(ctx context.Context, tx *sql.Tx, owner, agent, title string) (conversation, error) {
	if title == "" {
		title = "New chat"
	}
	conv := conversation{DelegationChain: []string{}, ID: store.Secret("ses_"), Agent: agent, Title: title, Created: now()}
	// Each personal chat owns a separate model session. Project discovery excludes these records.
	projectID := "personal_" + agent
	if _, err := tx.ExecContext(ctx, `INSERT INTO harness_projects(owner,id,agent,name,runner,workspace,tools) VALUES($1,$2,$3,'Personal conversations','','','[]') ON CONFLICT DO NOTHING`, owner, projectID, agent); err != nil {
		return conv, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO harness_sessions(owner,id,project,title,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$5)`, owner, conv.ID, projectID, title, conv.Created); err != nil {
		return conv, err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO harness_conversations(owner,id,agent,created) VALUES($1,$2,$3,$4)", owner, conv.ID, agent, conv.Created)
	return conv, err
}

const conversationsSQL = `SELECT c.id,c.agent,s.title,c.created,
 EXISTS(SELECT 1 FROM harness_inbox i WHERE i.owner=c.owner AND i.session=c.id AND i.status IN ('RUNNING','WAITING_REPAIR')),
 COALESCE((SELECT i.status='FAILED' FROM harness_inbox i WHERE i.owner=c.owner AND i.session=c.id AND i.source!='LEARNING' AND i.status IN ('FAILED','DONE') ORDER BY i.created DESC,i.id DESC LIMIT 1),false)
 , CASE WHEN rv.session IS NOT NULL THEN 'review'
 WHEN EXISTS(SELECT 1 FROM harness_inbox i WHERE i.owner=c.owner AND i.session=c.id AND i.source='WIKI_DREAM') THEN 'dream'
 WHEN EXISTS(SELECT 1 FROM harness_inbox i WHERE i.owner=c.owner AND i.session=c.id AND i.source='CONTEXT_REPAIR') THEN 'recovery' ELSE '' END
 , o.agent,o.session,NULLIF(o.task,''),NULLIF(o.model,''),COALESCE(o.chain,'[]') FROM harness_conversations c LEFT JOIN harness_review_chats rv ON rv.owner=c.owner AND rv.session=c.id LEFT JOIN harness_chat_origins o ON o.owner=c.owner AND o.id=c.id JOIN harness_sessions s ON s.owner=c.owner AND s.id=c.id WHERE c.owner=$1 AND c.agent=$2`

func scanConversation(row rowScanner) (conversation, error) {
	v := conversation{DelegationChain: []string{}}
	var chain string
	err := row.Scan(&v.ID, &v.Agent, &v.Title, &v.Created, &v.Running, &v.Failed, &v.InternalKind, &v.RequesterAgent, &v.RequesterSession, &v.RequesterTask, &v.RequesterModel, &chain)
	if err == nil {
		err = json.Unmarshal([]byte(chain), &v.DelegationChain)
	}
	return v, err
}
func getConversation(ctx context.Context, db reader, owner, agent, id string) (conversation, error) {
	return scanConversation(db.QueryRowContext(ctx, conversationsSQL+" AND c.id=$3", owner, agent, id))
}
func scanReceipt(row rowScanner) (receipt, error) {
	var r receipt
	var raw, status, answer, failure string
	err := row.Scan(&raw, &status, &answer, &failure)
	if err != nil {
		return r, err
	}
	err = json.Unmarshal([]byte(raw), &r)
	r.Status = status
	r.Answer = answer
	r.Error = failure
	return r, err
}
func getReceipt(ctx context.Context, db reader, owner, id string) (receipt, error) {
	return scanReceipt(db.QueryRowContext(ctx, "SELECT body,status,answer,error FROM harness_inbox WHERE owner=$1 AND id=$2", owner, id))
}
func enqueue(ctx context.Context, tx *sql.Tx, owner string, r receipt) error {
	if r.Source != dreamSource {
		var dreaming bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_inbox WHERE owner=$1 AND session=$2 AND source=$3)", owner, r.Session, dreamSource).Scan(&dreaming); err != nil {
			return err
		}
		if dreaming {
			return invalid("Dream chats are read-only")
		}
	}
	if r.Run == "" {
		r.Run = store.Secret("run_")
	}
	if r.Created == 0 {
		// Preserve arrival order even when two inputs arrive in the same millisecond.
		if _, err := tx.ExecContext(ctx, "UPDATE harness_sessions SET updated_at=updated_at WHERE owner=$1 AND id=$2", owner, r.Session); err != nil {
			return err
		}
		var last int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(created),0) FROM harness_inbox WHERE owner=$1 AND session=$2", owner, r.Session).Scan(&last); err != nil {
			return err
		}
		r.Created = max(now(), last+1)
	}
	insert, err := tx.ExecContext(ctx, `INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run) VALUES($1,$2,$3,$4,$5,$6,'PENDING','','',$7,$8) ON CONFLICT DO NOTHING`, owner, r.ID, r.Agent, r.Session, r.Source, jsonString(r), r.Created, r.Run)
	if err != nil {
		return err
	}
	if n, err := insert.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if learningEnabled() && (r.Source == "USER" || r.Source == "FEISHU") {
		_, err = tx.ExecContext(ctx, "INSERT INTO harness_problems(owner,session,root,question,created) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", owner, r.Session, r.Run, boundedText(r.Text, 240), r.Created)
	}
	if err != nil || r.Parent == "" {
		return err
	}
	switch r.Source {
	case "PROJECT", "AGENT_REPLY", "CHECK", "RECOVERY":
		if err := linkWork(ctx, tx, owner, r.Session, r.Parent, r.Run); err != nil {
			return err
		}
	}
	return inheritReply(ctx, tx, owner, r.Parent, r.Run)
}
func (s *Server) personalRoute(pattern string, fn func(*request, agentProfile) (any, error)) {
	s.route(pattern, business, func(c *request) (any, error) {
		id := c.PathValue("agent")
		if id == "" || id == "mainbot" {
			id = mainbot
		}
		if c.bearer != "" && (id != mainbot || pattern == "POST /personal/agents") {
			return nil, fail(403, "MAINBOT_ONLY", "Send the request to mainbot")
		}
		if err := s.ensureMain(c.Context(), c.id()); err != nil {
			return nil, err
		}
		p, err := getProfile(c.Context(), s.db, c.id(), id)
		if err != nil {
			return nil, err
		}
		if session := c.PathValue("session"); session != "" {
			chat, err := getConversation(c.Context(), s.db, c.id(), p.ID, session)
			if err != nil {
				return nil, err
			}
			if (chat.InternalKind == "review" || chat.InternalKind == "dream") && pattern == "POST /personal/agents/{agent}/conversations/{session}" {
				return nil, invalid("Learning chats are read-only")
			}
		}
		return fn(c, p)
	})
}
func (s *Server) personalRoutes() {
	const base = "/personal/agents/{agent}"
	const thread = base + "/conversations/{session}"
	s.personalRoute("GET /personal/defaults", func(c *request, p agentProfile) (any, error) {
		return obj{"mainbotAgentId": mainbot, "mainbotRunnerId": nullableString(p.Runner)}, nil
	})
	s.personalRoute("GET /personal/agents", func(c *request, p agentProfile) (any, error) {
		return s.agents(c.Context(), c.id(), c.URL.Query().Get("includeMemory") != "false")
	})
	s.personalRoute("POST /personal/agents", func(c *request, _ agentProfile) (any, error) {
		var input struct {
			agentProfile
			MemoryText *string `json:"memory"`
		}
		if err := c.body(&input); err != nil {
			return nil, err
		}
		p := input.agentProfile
		if p.ID == "" {
			return nil, invalid("Ask mainbot to create an Agent")
		}
		old, err := getProfile(c.Context(), s.db, c.id(), p.ID)
		if err != nil {
			return nil, err
		}
		if old.Runner != "" && p.Runner != old.Runner {
			return nil, invalid("An Agent stays bound to its Runner")
		}
		if p.Runner != "" && old.Runner == "" {
			r, err := getRunner(c.Context(), s.db, c.id(), p.Runner)
			if err != nil {
				return nil, err
			}
			if r.Hidden {
				return nil, invalid("Restore the Runner before binding an Agent")
			}
		}
		p.Source, p.Version, p.RevisionID = old.Source, old.Version, old.RevisionID
		p.Workspace = ""
		err = s.updateAgent(c.Context(), c.id(), &p, input.MemoryText)
		return p, err
	})
	s.personalRoute("POST /personal/mainbot/setup", func(c *request, p agentProfile) (any, error) {
		var b struct{ RunnerID, SourceWorkspace, SourceVersion, SourceRevision string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		if p.Runner != "" && p.Runner != b.RunnerID {
			return nil, fail(409, "MAINBOT_ALREADY_BOUND", "mainbot belongs to another Runner")
		}
		r, err := getRunner(c.Context(), s.db, c.id(), b.RunnerID)
		if err != nil {
			return nil, err
		}
		if !r.Workspaces {
			return nil, invalid("Select a Coding Runner")
		}
		p.Runner = b.RunnerID
		p.Source = b.SourceWorkspace
		p.Version = b.SourceVersion
		p.RevisionID = b.SourceRevision
		err = store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(c.Context(), "INSERT INTO harness_mainbot(owner,runner_id) VALUES($1,$2) ON CONFLICT DO NOTHING", c.id(), p.Runner); err != nil {
				return err
			}
			return saveAgent(c.Context(), tx, c.id(), &p)
		})
		if err != nil {
			return nil, err
		}
		return getAgent(c.Context(), s.db, c.id(), p.ID)
	})
	s.personalRoute("GET "+base+"/conversations", func(c *request, p agentProfile) (any, error) {
		rows, err := s.db.QueryContext(c.Context(), conversationsSQL+" ORDER BY c.created,c.id", c.id(), p.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []conversation{}
		for rows.Next() {
			v, err := scanConversation(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	})
	s.personalRoute("POST "+base+"/conversations", func(c *request, p agentProfile) (any, error) {
		var b struct{ Title string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		var v conversation
		err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
			var err error
			v, err = newConversation(c.Context(), tx, c.id(), p.ID, b.Title)
			return err
		})
		return v, err
	})
	s.personalRoute("POST "+thread+"/delete", func(c *request, p agentProfile) (any, error) {
		return nil, s.deleteSession(c.Context(), c.id(), c.PathValue("session"), p.ID)
	})
	s.personalRoute("GET "+base+"/cards/{task}/executions", s.taskExecutions)
	s.personalRoute("GET "+thread, s.inboxPage)
	s.personalRoute("POST "+thread, s.sendPersonal)
	s.personalRoute("GET "+thread+"/status", s.personalStatus)
	s.personalRoute("GET "+thread+"/history", s.personalHistory)
	s.personalRoute("GET "+thread+"/history/before", s.personalHistory)
	s.personalRoute("POST "+thread+"/rename", func(c *request, p agentProfile) (any, error) {
		var b struct{ Title string }
		if err := c.body(&b); err != nil {
			return nil, err
		}
		if strings.TrimSpace(b.Title) == "" {
			return nil, invalid("title is required")
		}
		_, err := s.db.ExecContext(c.Context(), "UPDATE harness_sessions SET title=$1 WHERE owner=$2 AND id=$3", b.Title, c.id(), c.PathValue("session"))
		if err != nil {
			return nil, err
		}
		return getConversation(c.Context(), s.db, c.id(), p.ID, c.PathValue("session"))
	})
	s.personalRoute("GET "+base+"/projects", func(c *request, p agentProfile) (any, error) { return s.ownedProjects(c.Context(), c.id(), p.ID) })
	s.personalRoute("GET "+base+"/cards", func(c *request, p agentProfile) (any, error) { return s.cards(c.Context(), c.id(), p.ID) })
	s.personalRoute("GET "+base+"/tools", func(c *request, p agentProfile) (any, error) { return personalCatalog(p), nil })
}
func (s *Server) agents(ctx context.Context, owner string, includeMemory bool) ([]agentProfile, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM harness_agents WHERE owner=$1 ORDER BY id", owner)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err != nil {
		return nil, err
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var memory string
	if includeMemory {
		docs, err := wiki.List(ctx, s.db, owner)
		if err != nil {
			return nil, err
		}
		memory = wiki.Text(docs)
	}
	out := []agentProfile{}
	for _, id := range ids {
		p, err := getProfile(ctx, s.db, owner, id)
		if err == nil && includeMemory {
			p.Memory = memory
		}
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}
func (s *Server) sendPersonal(c *request, p agentProfile) (any, error) {
	var b struct {
		Text, MessageID, ModelID string
		Images                   []imageRef
	}
	if err := c.body(&b); err != nil {
		return nil, err
	}
	if b.MessageID == "" {
		b.MessageID = store.Secret("msg_")
	}
	if !identifier.MatchString(b.MessageID) || strings.TrimSpace(b.Text) == "" && len(b.Images) == 0 {
		return nil, invalid("A message ID and content are required")
	}
	if err := validateImages(b.Images); err != nil {
		return nil, err
	}
	r := receipt{ID: b.MessageID, Session: c.PathValue("session"), Agent: p.ID, Text: b.Text, Model: b.ModelID, Images: b.Images, Source: "USER"}
	existing, err := getReceipt(c.Context(), s.db, c.id(), r.ID)
	if errors.Is(err, sql.ErrNoRows) {
		if !p.Enabled {
			return nil, fail(409, "AGENT_PAUSED", "Agent is paused")
		}
		if _, err = s.selectedModel(c.Context(), c.id(), b.ModelID); err != nil {
			return nil, fail(400, "MODEL_UNAVAILABLE", "Unknown or disabled model")
		}
		err = store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error { return enqueue(c.Context(), tx, c.id(), r) })
		if err != nil {
			return nil, err
		}
		existing, err = getReceipt(c.Context(), s.db, c.id(), r.ID)
	}
	if err != nil {
		return nil, err
	}
	if existing.Agent != p.ID || existing.Session != r.Session || existing.Text != r.Text || existing.Model != r.Model || !slices.Equal(existing.Images, r.Images) {
		return nil, fail(409, "MESSAGE_CONFLICT", "Message ID already used for different content")
	}
	s.signal("personal-work")
	return existing, nil
}
func (s *Server) inboxPage(c *request, p agentProfile) (any, error) {
	id := c.PathValue("session")
	query := "SELECT i.body,i.status,i.answer,i.error,COALESCE(t.app,''),COALESCE(t.recipient,''),COALESCE(t.delivered,true),COALESCE(t.attempts,0),COALESCE(t.problem,'') FROM harness_inbox i LEFT JOIN harness_reply_target t ON t.owner=i.owner AND t.id=i.run WHERE i.owner=$1 AND i.session=$2 AND i.source!='LEARNING'"
	args := []any{c.id(), id}
	if before := c.URL.Query().Get("before"); before != "" {
		r, err := getReceipt(c.Context(), s.db, c.id(), before)
		if err != nil || r.Session != id {
			return nil, invalid("Unknown message cursor")
		}
		query += " AND (i.created,i.id)<($3,$4)"
		args = append(args, r.Created, r.ID)
	}
	rows, err := s.db.QueryContext(c.Context(), query+" ORDER BY i.created DESC,i.id DESC LIMIT 41", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []receipt{}
	for rows.Next() {
		var r receipt
		var raw, status, answer, failure, app, recipient string
		var delivered bool
		var attempts int
		var problem string
		err := rows.Scan(&raw, &status, &answer, &failure, &app, &recipient, &delivered, &attempts, &problem)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &r)
		}
		r.Status, r.Answer, r.Error = status, answer, failure
		r.Delivered, r.DeliveryAttempts, r.DeliveryError = delivered, attempts, problem
		if app != "" {
			r.ReplyTo = obj{"channel": "feishu", "accountId": app, "recipientId": recipient}
		}
		if err != nil {
			return nil, err
		}
		messages = append(messages, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var next any
	if len(messages) > 40 {
		messages = messages[:40]
		next = messages[39].ID
	}
	slices.Reverse(messages)
	messages = slices.DeleteFunc(messages, func(r receipt) bool { return r.Source == "LEARNING" })
	return obj{"messages": messages, "nextBefore": next}, nil
}
func (s *Server) personalStatus(c *request, p agentProfile) (any, error) {
	session := c.PathValue("session")
	conv, err := getConversation(c.Context(), s.db, c.id(), p.ID, session)
	if err != nil {
		return nil, err
	}
	out := obj{"agentId": p.ID, "sessionId": session, "title": conv.Title, "enabled": p.Enabled, "queuedMessages": 0, "runningMessages": 0, "completedMessages": 0, "failedMessages": 0, "pendingProjectRuns": 0, "openTasks": 0, "completedTasks": 0, "cancelledTasks": 0, "nextCheckAt": 0, "latestFailure": nil}
	rows, err := s.db.QueryContext(c.Context(), "SELECT status,COUNT(*) FROM harness_inbox WHERE owner=$1 AND session=$2 AND source!='LEARNING' GROUP BY status", c.id(), session)
	if err != nil {
		return nil, err
	}
	fields := map[string]string{"PENDING": "queuedMessages", "RUNNING": "runningMessages", "WAITING_REPAIR": "runningMessages", "DONE": "completedMessages", "FAILED": "failedMessages"}
	for rows.Next() {
		var status string
		var n int
		if err = rows.Scan(&status, &n); err != nil {
			break
		}
		if k := fields[status]; k != "" {
			out[k] = int(asInt(out[k])) + n
		}
	}
	rows.Close()
	if err != nil {
		return nil, err
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var pending int
	if err = s.db.QueryRowContext(c.Context(), "SELECT COUNT(*) FROM harness_delegations WHERE owner=$1 AND conversation=$2", c.id(), session).Scan(&pending); err != nil {
		return nil, err
	}
	out["pendingProjectRuns"] = pending
	if n := out["failedMessages"].(int); n > 0 {
		r, err := scanReceipt(s.db.QueryRowContext(c.Context(), "SELECT body,status,answer,error FROM harness_inbox WHERE owner=$1 AND session=$2 AND status='FAILED' AND source!='LEARNING' ORDER BY created DESC,id DESC LIMIT 1", c.id(), session))
		if err != nil {
			return nil, err
		}
		out["latestFailure"] = obj{"id": r.ID, "source": r.Source, "error": r.Error, "createdAt": r.Created}
	}
	tasks, err := s.cards(c.Context(), c.id(), p.ID)
	if err != nil {
		return nil, err
	}
	for _, task := range tasks {
		if task["conversationId"] != session {
			continue
		}
		k := "openTasks"
		switch task["status"] {
		case "DONE":
			k = "completedTasks"
		case "CANCELLED":
			k = "cancelledTasks"
		}
		out[k] = out[k].(int) + 1
		if due := asInt(task["nextCheckAt"]); k == "openTasks" && due > 0 && (asInt(out["nextCheckAt"]) == 0 || due < asInt(out["nextCheckAt"])) {
			out["nextCheckAt"] = due
		}
	}
	if id := c.URL.Query().Get("messageId"); id != "" {
		r, err := getReceipt(c.Context(), s.db, c.id(), id)
		if err != nil || r.Session != session {
			return nil, sql.ErrNoRows
		}
		out["message"] = obj{"id": r.ID, "status": r.Status, "answer": r.Answer, "error": r.Error}
	}
	return out, nil
}
func (s *Server) personalHistory(c *request, p agentProfile) (any, error) {
	session := c.PathValue("session")
	q := c.URL.Query()
	limit := 40
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return nil, invalid("limit must be between 1 and 100")
		}
		limit = n
	}
	reverse := strings.HasSuffix(c.URL.Path, "/before")
	cursor := q.Get("after")
	if reverse {
		cursor = q.Get("before")
	}
	query := "SELECT m.id,m.run,t.body,m.created_at FROM harness_messages m JOIN harness_transcripts t ON t.owner=m.owner AND t.session=m.session AND t.id=m.id WHERE m.owner=$1 AND m.session=$2"
	args := []any{c.id(), session}
	if cursor != "" {
		var seq int64
		if err := s.db.QueryRowContext(c.Context(), "SELECT seq FROM harness_messages WHERE owner=$1 AND session=$2 AND id=$3", c.id(), session, cursor).Scan(&seq); err != nil {
			return nil, invalid("Unknown history cursor")
		}
		if reverse {
			query += " AND seq<$3"
		} else {
			query += " AND seq>$3"
		}
		args = append(args, seq)
	}
	query += " ORDER BY seq"
	if reverse {
		query += " DESC"
	}
	query += " LIMIT " + strconv.Itoa(limit+1)
	rows, err := s.db.QueryContext(c.Context(), query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []obj{}
	for rows.Next() {
		var id, run, raw string
		var ms int64
		if err := rows.Scan(&id, &run, &raw, &ms); err != nil {
			return nil, err
		}
		var m obj
		if err = json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, err
		}
		m["messageId"] = id
		m["runId"] = run
		m["sessionId"] = session
		m["createdAt"] = stamp(ms)
		messages = append(messages, m)
	}
	more := len(messages) > limit
	if more {
		messages = messages[:limit]
	}
	var next any
	if len(messages) > 0 {
		next = messages[len(messages)-1]["messageId"]
	} else if cursor != "" && !reverse {
		next = cursor
	}
	k := "nextAfter"
	if reverse {
		k = "nextBefore"
		slices.Reverse(messages)
	}
	return obj{"sessionId": session, "messages": messages, k: next, "hasMore": more}, rows.Err()
}
