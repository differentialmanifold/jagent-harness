package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type imageRef struct {
	Detail string `json:"detail,omitempty"`
	Name   string `json:"name"`
	Type   string `json:"mediaType"`
	URL    string `json:"url"`
}
type input struct {
	Role    string     `json:"role"`
	Content any        `json:"content"`
	CallID  string     `json:"toolCallId,omitempty"`
	Status  string     `json:"status,omitempty"`
	Images  []imageRef `json:"images,omitempty"`
}
type submission struct {
	Session      string       `json:"sessionId"`
	Run          string       `json:"runId"`
	Model        string       `json:"modelId,omitempty"`
	Messages     []input      `json:"messages"`
	Stream       bool         `json:"stream"`
	Tools        []model.Tool `json:"clientTools"`
	Instructions string       `json:"clientInstructions,omitempty"`
}
type call struct {
	ID        string         `json:"toolCallId"`
	Turn      string         `json:"turnId"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}
type response struct {
	Session     string   `json:"sessionId"`
	Run         string   `json:"runId"`
	Status      string   `json:"status"`
	Answer      string   `json:"answer,omitempty"`
	Tools       []call   `json:"toolCalls"`
	Attachments []string `json:"attachmentIds,omitempty"`
}
type job struct {
	RepairTarget      string     `json:"repairTarget,omitempty"`
	ResumeContext     bool       `json:"resumeContext,omitempty"`
	OutputLimit       int        `json:"outputLimitBytes,omitempty"`
	KnowledgeRevision int        `json:"knowledgeRevision,omitempty"`
	Agent             string     `json:"personalAgentId,omitempty"`
	Runner            string     `json:"runnerId,omitempty"`
	Workspace         string     `json:"workspace,omitempty"`
	Request           submission `json:"request"`
	Status            string     `json:"status"`
	Cancelled         bool       `json:"cancelled"`
	Response          *response  `json:"response"`
}

func getJob(ctx context.Context, db reader, owner, id string) (job, error) {
	var j job
	var raw, result, status string
	var stopped bool
	var resume bool
	err := db.QueryRowContext(ctx, "SELECT job,phase,cancelled,response,EXISTS(SELECT 1 FROM harness_context_recoveries WHERE owner=$1 AND run=$2) FROM harness_runs WHERE owner=$1 AND id=$2", owner, id).Scan(&raw, &status, &stopped, &result, &resume)
	if err != nil {
		return j, err
	}
	if err = json.Unmarshal([]byte(raw), &j); err != nil {
		return j, err
	}
	j.ResumeContext = resume
	j.Status = status
	j.Cancelled = stopped
	if result != "" {
		err = json.Unmarshal([]byte(result), &j.Response)
	}
	return j, err
}
func initial(j job, status string) response {
	return response{Session: j.Request.Session, Run: j.Request.Run, Status: status, Tools: []call{}}
}
func (s *Server) runRoutes() {
	s.route("POST /runners/{id}/runs/{run}/outputs/{digest}", bearerOnly, s.uploadOutput)
	s.route("POST /chat", business, s.submit)
	s.route("POST /runners/chat", bearerOnly, s.runnerChat)
	s.route("POST /runners/{id}/events", bearerOnly, s.runnerEvent)
	s.route("POST /runners/{id}/complete", bearerOnly, s.completeJob)
	s.route("POST /runners/{id}/runs/{run}/recover", bearerOnly, s.recoverJob)
	s.route("GET /runners/runs/{run}", business, func(c *request) (any, error) { return getJob(c.Context(), s.db, c.id(), c.PathValue("run")) })
	s.route("GET /runners/runs/{run}/events", business, func(c *request) (any, error) {
		j, err := getJob(c.Context(), s.db, c.id(), c.PathValue("run"))
		if err != nil {
			return nil, err
		}
		return s.observe(c, j, true)
	})
	s.route("GET /sessions/{id}/state", business, s.state)
	s.route("POST /runs/{id}/stop", business, s.stop)
	s.route("POST /runs/{id}/inputs", business, s.steer)
	s.route("GET /sessions/{id}/events", business, s.sessionEvents)
	s.route("GET /sessions/{id}/events/before", business, s.before)
}
func (s *Server) submit(c *request) (any, error) {
	var raw map[string]json.RawMessage
	if err := c.body(&raw); err != nil {
		return nil, err
	}
	for k := range raw {
		if !slices.Contains([]string{"sessionId", "runId", "modelId", "messages", "stream"}, k) {
			return nil, invalid("Unknown public chat field: " + k)
		}
	}
	var req submission
	if err := json.Unmarshal([]byte(jsonString(raw)), &req); err != nil {
		return nil, invalid("Invalid chat request")
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" || req.Messages[0].Content == nil {
		return nil, invalid("Submit one user message")
	}
	if req.Run == "" {
		req.Run = store.Secret("run_")
	}
	if !toolName.MatchString(req.Run) {
		return nil, invalid("Invalid run ID")
	}
	j, err := s.enqueueRun(c.Context(), c.id(), req, "", nil)
	if err != nil {
		return nil, err
	}
	s.startJob(c.id(), j)
	return s.observe(c, j, strings.Contains(c.Header.Get("Accept"), "text/event-stream"))
}
func (s *Server) enqueueRun(ctx context.Context, owner string, req submission, agent string, linked func(*sql.Tx) error) (job, error) {
	var j job
	chosen, err := s.selectedModel(ctx, owner, req.Model)
	if err != nil {
		return j, err
	}
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		ss, err := getSession(ctx, tx, owner, req.Session)
		if err != nil {
			return err
		}
		p, err := getProject(ctx, tx, owner, ss.Project)
		if err != nil {
			return err
		}
		var conv string
		e := tx.QueryRowContext(ctx, "SELECT agent FROM harness_conversations WHERE owner=$1 AND id=$2", owner, req.Session).Scan(&conv)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if conv != agent {
			return invalid("Use the personal conversation endpoint for Agent messages")
		}
		j = job{Agent: agent, Runner: p.Runner, Workspace: p.Workspace, Status: "RUNNING", Request: req}
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT bytes FROM harness_project_output_limits WHERE owner=$1 AND project=$2),$3)", owner, p.ID, defaultOutputLimit).Scan(&j.OutputLimit); err != nil {
			return err
		}
		if agent == mainbot {
			var raw string
			err := tx.QueryRowContext(ctx, "SELECT body FROM harness_inbox WHERE owner=$1 AND run=$2 AND session=$3 AND source='CONTEXT_REPAIR'", owner, req.Run, req.Session).Scan(&raw)
			if err == nil {
				var r receipt
				if err = json.Unmarshal([]byte(raw), &r); err != nil {
					return err
				}
				j.RepairTarget = r.Sender
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if agent != "" {
			a, err := getAgent(ctx, tx, owner, agent)
			if err != nil {
				return err
			}
			j.KnowledgeRevision = a.Revision
		}
		j.Request.Tools = []model.Tool{}
		if p.Runner != "" {
			r, err := getRunner(ctx, tx, owner, p.Runner)
			if err != nil {
				return err
			}
			if r.Hidden || !r.Online {
				return fail(409, "RUNNER_OFFLINE", "Runner unavailable")
			}
			j.Status = "QUEUED"
			j.Request.Stream = true
			j.Request.Instructions = r.Instructions
			for _, t := range r.Tools {
				if slices.Contains(p.Enabled, t.Name) {
					j.Request.Tools = append(j.Request.Tools, t)
				}
			}
		}
		var pending bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM harness_runs WHERE owner=$1 AND session=$2 AND pending!='[]' AND NOT cancelled)`, owner, req.Session).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return fail(409, "PENDING_TOOLS", "Resolve pending tool results first")
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO harness_runs(owner,id,session,runner,phase,cancelled,job,response,pending,started_at) VALUES($1,$2,$3,$4,$5,false,$6,'','[]',$7) ON CONFLICT DO NOTHING`, owner, req.Run, req.Session, p.Runner, j.Status, jsonString(j), now())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fail(409, "RUN_ACTIVE", "Run ID or session is already active")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO harness_run_models(owner,id,config,timeout) VALUES($1,$2,$3,$4)", owner, req.Run, jsonString(chosen.Config), int64(chosen.HTTP.Timeout)); err != nil {
			return err
		}
		if linked != nil {
			return linked(tx)
		}
		return nil
	})
	return j, err
}
func (s *Server) startJob(owner string, j job) {
	if j.Runner == "" {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			in := j.Request.Messages
			if j.ResumeContext {
				in = nil
			}
			res, err := s.advance(owner, j, in)
			if s.ctx.Err() != nil {
				return
			}
			if err != nil {
				res = initial(j, "INTERRUPTED")
				res.Answer = problemFor(err).Message
			}
			if err := s.finish(s.ctx, owner, j, res); err != nil && !errors.Is(err, context.Canceled) {
				log.Print(err)
			}
		}()
	} else {
		s.signal(key(owner, "runner", j.Runner))
	}
}
func (s *Server) pollJobs(c *request, id string, active map[string]bool, available bool, out obj) error {
	return store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		for run := range active {
			var stop bool
			err := tx.QueryRowContext(c.Context(), "SELECT cancelled OR phase NOT IN ('QUEUED','CLAIMED') FROM harness_runs WHERE owner=$1 AND runner=$2 AND id=$3", c.id(), id, run).Scan(&stop)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if stop {
				runs, _ := out["cancelledRuns"].([]string)
				out["cancelledRuns"] = append(runs, run)
			}
		}
		if !available {
			return nil
		}
		rows, err := tx.QueryContext(c.Context(), "SELECT id FROM harness_runs WHERE owner=$1 AND runner=$2 AND phase IN ('QUEUED','CLAIMED') ORDER BY started_at,id", c.id(), id)
		if err != nil {
			return err
		}
		var next string
		for rows.Next() {
			var v string
			if err = rows.Scan(&v); err != nil {
				break
			}
			if !active[v] {
				next = v
				break
			}
		}
		rows.Close()
		if err != nil {
			return err
		}
		if err = rows.Err(); err != nil || next == "" {
			return err
		}
		if _, err = tx.ExecContext(c.Context(), "UPDATE harness_runs SET phase='CLAIMED' WHERE owner=$1 AND id=$2 AND phase='QUEUED'", c.id(), next); err != nil {
			return err
		}
		j, err := getJob(c.Context(), tx, c.id(), next)
		if err == nil && j.Status == "CLAIMED" {
			out["job"] = j
		}
		return err
	})
}
func (s *Server) claimed(c *request, id, run, session string) (job, error) {
	if err := s.runnerAuth(c, id); err != nil {
		return job{}, err
	}
	j, err := getJob(c.Context(), s.db, c.id(), run)
	if err != nil {
		return j, err
	}
	if id != j.Runner || j.Request.Session != session {
		return j, fail(403, "WRONG_RUNNER", "Job belongs to another Runner or session")
	}
	return j, nil
}
func (s *Server) runnerChat(c *request) (any, error) {
	var req submission
	if err := c.body(&req); err != nil {
		return nil, err
	}
	j, err := s.claimed(c, c.Header.Get("X-Runner-Id"), req.Run, req.Session)
	if err != nil {
		return nil, err
	}
	if j.Status != "CLAIMED" {
		return nil, fail(409, "JOB_NOT_CLAIMED", "Job is not claimed")
	}
	if len(req.Messages) == 0 && !j.ResumeContext || len(req.Messages) > 128 {
		return nil, invalid("Messages are required")
	}
	if len(req.Messages) > 0 && req.Messages[0].Role == "user" && !reflect.DeepEqual(req.Messages, j.Request.Messages) {
		return nil, invalid("Initial message differs from claimed job")
	}
	if !strings.Contains(c.Header.Get("Accept"), "text/event-stream") {
		return s.advance(c.id(), j, req.Messages)
	}
	owner := c.id()
	var last int64
	if err := s.db.QueryRowContext(c.Context(), "SELECT COALESCE(MAX(seq),0) FROM harness_events WHERE owner=$1 AND session=$2", owner, req.Session).Scan(&last); err != nil {
		return nil, err
	}
	type exchange struct {
		res response
		err error
	}
	done := make(chan exchange, 1)
	s.wg.Add(1)
	go func() { defer s.wg.Done(); res, err := s.advance(owner, j, req.Messages); done <- exchange{res, err} }()
	startStream(c)
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	var finished *exchange
	for {
		wake := s.listen(key(owner, "session", req.Session))
		events, next, err := s.events(c.Context(), owner, req.Session, req.Run, last)
		if err != nil {
			return served, err
		}
		for _, e := range events {
			if err := send(c, e.Type, e); err != nil {
				return served, err
			}
		}
		last = next
		if finished != nil {
			if finished.err != nil {
				return served, send(c, "error", problemFor(finished.err))
			}
			return served, send(c, "response", finished.res)
		}
		select {
		case item := <-done:
			finished = &item
		case <-wake:
		case <-c.Context().Done():
			return served, c.Context().Err()
		case <-timer.C:
			if err := s.authorize(c, bearerOnly); err != nil {
				return served, err
			}
			if _, err := c.w.Write([]byte(": keepalive\n\n")); err != nil {
				return served, err
			}
		}
	}
}
func (s *Server) completeJob(c *request) (any, error) {
	var res response
	if err := c.body(&res); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"COMPLETED", "INTERRUPTED", "CANCELLED"}, res.Status) {
		return nil, invalid("Expected a terminal result")
	}
	j, err := s.claimed(c, c.PathValue("id"), res.Run, res.Session)
	if err != nil {
		return nil, err
	}
	if j.Status == "QUEUED" {
		return nil, fail(409, "JOB_NOT_CLAIMED", "Job is not claimed")
	}
	return obj{"accepted": true}, s.finish(c.Context(), c.id(), j, res)
}
func (s *Server) finish(ctx context.Context, owner string, j job, res response) error {
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := getJob(ctx, tx, owner, j.Request.Run)
		if err != nil {
			return err
		}
		if current.Response != nil && current.Status != "CLAIMED" && current.Status != "RUNNING" {
			return nil
		}
		if current.Cancelled {
			res.Status = "CANCELLED"
		}
		if res.Tools == nil {
			res.Tools = []call{}
		}
		_, err = tx.ExecContext(ctx, "UPDATE harness_runs SET phase=$1,response=$2 WHERE owner=$3 AND id=$4", res.Status, jsonString(res), owner, res.Run)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status='FAILED',error='Originating run stopped before recovery' WHERE owner=$1 AND status='PENDING' AND id IN (SELECT receipt FROM harness_context_recoveries WHERE owner=$1 AND run=$2)", owner, j.Request.Run); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM harness_context_recoveries WHERE owner=$1 AND run=$2", owner, j.Request.Run); err != nil {
			return err
		}
		event := "agent_end"
		if res.Status == "CANCELLED" {
			event = "agent_stopped"
		} else if res.Status == "INTERRUPTED" {
			event = "agent_error"
		}
		if err := addEvent(ctx, tx, owner, j.Request.Session, res.Run, "", event, obj{"status": res.Status, "message": res.Answer}); err != nil {
			return err
		}
		return s.onFinished(ctx, tx, owner, j, res)
	})
	s.signal(key(owner, "session", j.Request.Session))
	s.signal("personal-work")
	return err
}
func (s *Server) recoverJob(c *request) (any, error) {
	id := c.PathValue("id")
	run := c.PathValue("run")
	if err := s.runnerAuth(c, id); err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(c.Context(), `UPDATE harness_runs SET phase='CLAIMED',response='' WHERE owner=$1 AND id=$2 AND runner=$3 AND pending!='[]' AND phase='INTERRUPTED' AND NOT cancelled`, c.id(), run, id)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, fail(409, "RECOVERY_CONFLICT", "No interrupted job with pending results")
	}
	return getJob(c.Context(), s.db, c.id(), run)
}
func (s *Server) state(c *request) (any, error) {
	var id, pending string
	err := s.db.QueryRowContext(c.Context(), "SELECT id,pending FROM harness_runs WHERE owner=$1 AND session=$2 ORDER BY started_at DESC,id DESC LIMIT 1", c.id(), c.PathValue("id")).Scan(&id, &pending)
	if err != nil {
		return nil, err
	}
	j, err := getJob(c.Context(), s.db, c.id(), id)
	if err != nil {
		return nil, err
	}
	if pending != "[]" && !j.Cancelled {
		r := initial(j, "REQUIRES_ACTION")
		err = json.Unmarshal([]byte(pending), &r.Tools)
		return r, err
	}
	if j.Response != nil {
		return j.Response, nil
	}
	if j.Status == "INTERRUPTED" {
		return initial(j, j.Status), nil
	}
	return initial(j, "RUNNING"), nil
}
func (s *Server) stop(c *request) (any, error) {
	return obj{"accepted": true}, s.stopRun(c.Context(), c.id(), c.PathValue("id"))
}
func (s *Server) stopRun(ctx context.Context, owner, run string) error {
	j, err := getJob(ctx, s.db, owner, run)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE harness_runs SET cancelled=true WHERE owner=$1 AND id=$2 AND phase IN ('QUEUED','CLAIMED','RUNNING')", owner, run)
	if err != nil {
		return err
	}
	s.mu.Lock()
	cancel := s.running[key(owner, "run", run)]
	if cancel != nil {
		cancel()
	}
	s.mu.Unlock()
	if j.Status == "QUEUED" {
		err = s.finish(ctx, owner, j, initial(j, "CANCELLED"))
	}
	s.signal(key(owner, "runner", j.Runner))
	return err
}
func (s *Server) steer(c *request) (any, error) {
	var b struct {
		InputID, Content string
		Images           []imageRef
	}
	if err := c.body(&b); err != nil {
		return nil, err
	}
	if b.InputID == "" {
		b.InputID = store.Secret("input_")
	}
	return s.addInput(c.Context(), c.id(), c.PathValue("id"), b.InputID, b.Content, b.Images)
}
func (s *Server) addInput(ctx context.Context, owner, run, id, content string, images []imageRef) (any, error) {
	if !identifier.MatchString(id) || strings.TrimSpace(content) == "" && len(images) == 0 {
		return nil, invalid("A valid input and content are required")
	}
	if err := validateImages(images); err != nil {
		return nil, err
	}
	value := jsonString(input{Role: "user", Content: content, Images: images})
	status := "REJECTED"
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE harness_runs SET phase=phase WHERE owner=$1 AND id=$2", owner, run); err != nil {
			return err
		}
		j, err := getJob(ctx, tx, owner, run)
		if err != nil {
			return err
		}
		var prior string
		err = tx.QueryRowContext(ctx, "SELECT body FROM harness_inputs WHERE owner=$1 AND run=$2 AND id=$3", owner, run, id).Scan(&prior)
		if err == nil {
			if prior != value {
				return fail(409, "INPUT_CONFLICT", "Input ID already has different content")
			}
			status = "ACCEPTED"
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if j.Cancelled || !slices.Contains([]string{"QUEUED", "CLAIMED", "RUNNING"}, j.Status) {
			return nil
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO harness_inputs(owner,run,id,body,created_at,applied) SELECT $1,$2,$3,$4,$5,false WHERE NOT EXISTS(SELECT 1 FROM harness_closed_inputs WHERE owner=$1 AND run=$2)", owner, run, id, value, now())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if n > 0 {
			status = "ACCEPTED"
		}
		return err
	})
	return obj{"inputId": id, "status": status}, err
}
func (s *Server) runnerEvent(c *request) (any, error) {
	var event streamEvent
	if err := c.body(&event); err != nil {
		return nil, err
	}
	j, err := s.claimed(c, c.PathValue("id"), event.Run, event.Session)
	if err != nil {
		return nil, err
	}
	if j.Status != "CLAIMED" || event.Type != "tool_execution_start" && event.Type != "tool_execution_end" {
		return nil, invalid("Invalid local tool event")
	}
	return obj{"accepted": true}, s.event(c.Context(), c.id(), j, event.Turn, event.Type, event.Payload)
}

func (s *Server) interruptAbandoned(ctx context.Context) error {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT owner,id FROM harness_runs WHERE phase='RUNNING' AND runner='' AND NOT EXISTS(SELECT 1 FROM harness_context_recoveries c WHERE c.owner=harness_runs.owner AND c.run=harness_runs.id)")
		if err != nil {
			return err
		}
		var abandoned [][2]string
		for rows.Next() {
			var v [2]string
			if err = rows.Scan(&v[0], &v[1]); err != nil {
				break
			}
			abandoned = append(abandoned, v)
		}
		rows.Close()
		if err != nil {
			return err
		}
		if err = rows.Err(); err != nil {
			return err
		}
		for _, v := range abandoned {
			j, err := getJob(ctx, tx, v[0], v[1])
			if err != nil {
				return err
			}
			res := initial(j, "INTERRUPTED")
			res.Answer = "Harness restarted during the run"
			if _, err := tx.ExecContext(ctx, "UPDATE harness_runs SET phase='INTERRUPTED',response=$1,pending='[]' WHERE owner=$2 AND id=$3", jsonString(res), v[0], v[1]); err != nil {
				return err
			}
			if err := addEvent(ctx, tx, v[0], j.Request.Session, v[1], "", "agent_end", obj{"response": res}); err != nil {
				return err
			}
		}
		return nil
	})
}
