package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"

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
	source      string     // Personal inbox source, set by the dispatcher.
	toolName    string     // Resolved from the pending call, never supplied by a Runner.
	Role        string     `json:"role"`
	Content     any        `json:"content"`
	CallID      string     `json:"toolCallId,omitempty"`
	Status      string     `json:"status,omitempty"`
	OutputFiles []string   `json:"outputFiles,omitempty"`
	Images      []imageRef `json:"images,omitempty"`
	Files       []fileRef  `json:"files,omitempty"`
}
type submission struct {
	OriginDevice string       `json:"-"`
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
	executed    bool     // A personal Agent completed an operational tool call in this turn.
	SkillSHA    string   `json:"skillArchiveSha256,omitempty"`
	Session     string   `json:"sessionId"`
	Run         string   `json:"runId"`
	Status      string   `json:"status"`
	Answer      string   `json:"answer,omitempty"`
	Tools       []call   `json:"toolCalls"`
	Attachments []string `json:"attachmentIds,omitempty"`
}
type job struct {
	executing     bool       // Set only while this process advances the model.
	OriginDevice  string     `json:"originDeviceId,omitempty"`
	RepairTarget  string     `json:"repairTarget,omitempty"`
	ResumeContext bool       `json:"resumeContext,omitempty"`
	OutputLimit   int        `json:"outputLimitBytes,omitempty"`
	Agent         string     `json:"personalAgentId,omitempty"`
	Device        string     `json:"deviceId,omitempty"`
	Workspace     string     `json:"workspace,omitempty"`
	Request       submission `json:"request"`
	Status        string     `json:"status"`
	Cancelled     bool       `json:"cancelled"`
	Response      *response  `json:"response"`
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
	s.route("GET /sessions/{session}/files/{id}", business, func(c *request) (any, error) { return s.serveFile(c, c.PathValue("session")) })
	s.route("GET /device/runs/{run}/files/{id}", deviceOnly, s.runnerFile)
	s.route("GET /device/runs/{run}/skills", deviceOnly, s.runnerSkills)
	s.route("POST /chat", business, s.submit)
	s.route("POST /device/chat", deviceOnly, s.runnerChat)
	s.route("POST /device/events", deviceOnly, s.runnerEvent)
	s.route("POST /device/complete", deviceOnly, s.completeJob)
	s.route("POST /device/runs/{run}/recover", deviceOnly, s.recoverJob)
	s.route("GET /device/runs/{run}", deviceOnly, func(c *request) (any, error) {
		j, err := getJob(c.Context(), s.db, c.id(), c.PathValue("run"))
		if err == nil && j.Device != c.device {
			return nil, sql.ErrNoRows
		}
		return j, err
	})
	s.route("GET /runs/{run}/events", business, func(c *request) (any, error) {
		run := c.PathValue("run")
		var session string
		if err := s.db.QueryRowContext(c.Context(), "SELECT session FROM harness_runs WHERE owner=$1 AND id=$2", c.id(), run).Scan(&session); err != nil {
			return nil, err
		}
		return s.observe(c, session, run, true)
	})
	s.route("GET /sessions/{id}/state", deviceRead, s.state)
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
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" {
		return nil, invalid("Submit one user message")
	}
	if req.Messages[0].Content == nil {
		if len(req.Messages[0].Images)+len(req.Messages[0].Files) == 0 {
			return nil, invalid("Submit one user message")
		}
		req.Messages[0].Content = ""
	}
	if req.Run == "" {
		req.Run = store.Secret("run_")
	}
	if !toolName.MatchString(req.Run) {
		return nil, invalid("Invalid run ID")
	}
	req.OriginDevice = c.user.OriginDevice
	j, err := s.enqueueRun(c.Context(), c.id(), req, "", nil)
	if err != nil {
		return nil, err
	}
	s.startJob(c.id(), j)
	if c.Header.Get("Prefer") == "respond-async" {
		c.w.Header().Set("Content-Type", "application/json")
		c.w.WriteHeader(202)
		return obj{"runId": j.Request.Run, "sessionId": j.Request.Session, "status": j.Status}, nil
	}
	return s.observe(c, j.Request.Session, j.Request.Run, strings.Contains(c.Header.Get("Accept"), "text/event-stream"))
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
		if agent == "" {
			for _, m := range req.Messages {
				if err := prepareAttachments(ctx, tx, owner, req.Session, m.Images, m.Files); err != nil {
					return err
				}
			}
		}
		j = job{OriginDevice: req.OriginDevice, Agent: agent, Device: p.Device, Workspace: p.Workspace, Status: "RUNNING", Request: req}
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT bytes FROM harness_project_output_limits WHERE owner=$1 AND project=$2),$3)", owner, p.ID, defaultOutputLimit).Scan(&j.OutputLimit); err != nil {
			return err
		}
		if agent == primaryAgentID {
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
		j.Request.Tools = []model.Tool{}
		if p.Device != "" {
			r, err := getDevice(ctx, tx, owner, p.Device)
			if err != nil {
				return err
			}
			if r.Hidden || !r.Online {
				return fail(409, "RUNNER_OFFLINE", "Device unavailable")
			}
			j.Request.Stream = true
			j.Request.Instructions = r.Instructions
			for _, t := range r.Tools {
				if t.Name != submitReviewTool.Name && t.Name != dreamTool.Name && slices.Contains(p.Enabled, t.Name) {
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
		worker := s.worker
		if agent == "" || j.Device != "" {
			j.Status = "QUEUED"
			worker = ""
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at,worker_id) VALUES($1,$2,$3,$4,$5,false,$6,'','[]',$7,$8) ON CONFLICT DO NOTHING`, owner, req.Run, req.Session, p.Device, j.Status, jsonString(j), now(), worker)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if agent != "" {
				return errDecisionUnavailable
			}
			return fail(409, "RUN_ACTIVE", "Run ID or session is already active")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO harness_run_models(owner,id,config,timeout) VALUES($1,$2,$3,$4)", owner, req.Run, jsonString(chosen.Config), int64(model.ConfiguredTimeout(chosen.HTTP))); err != nil {
			return err
		}
		if linked != nil {
			return linked(tx)
		}
		return nil
	})
	return j, err
}

// Claim the oldest available Projects in one update. Other replicas may have
// taken some of the Projects seen when allocating slots.
func (s *Server) dispatchProjects(ctx context.Context, slots int) error {
	if slots == 0 {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `UPDATE harness_runs SET phase='RUNNING',worker_id=$1
 WHERE phase='QUEUED' AND NOT cancelled AND device_id='' AND EXISTS (SELECT 1 FROM harness_instances WHERE id=$1) AND (owner,id) IN (
 SELECT owner,id FROM harness_runs WHERE phase='QUEUED' AND NOT cancelled AND device_id=''
 ORDER BY started_at,owner,id LIMIT $2) RETURNING owner,job`, s.worker, slots)
	if err != nil {
		return err
	}
	defer rows.Close()
	type pending struct {
		owner string
		j     job
	}
	var jobs []pending
	for rows.Next() {
		var owner, raw string
		if err := rows.Scan(&owner, &raw); err != nil {
			return err
		}
		var j job
		if err := json.Unmarshal([]byte(raw), &j); err != nil {
			return err
		}
		j.Status = "RUNNING"
		jobs = append(jobs, pending{owner, j})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range jobs {
		s.startJob(item.owner, item.j)
	}
	return nil
}

func (s *Server) startJob(owner string, j job) {
	if j.Status == "QUEUED" && j.Device == "" {
		s.signal("personal-work")
		return
	}
	if j.Device == "" {
		s.startWorker(func() {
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
			save := func() error { return s.finish(s.ctx, owner, j, res) }
			if err := persistResult(s.ctx, save); err != nil && s.ctx.Err() == nil && !errors.Is(err, errExpired) {
				// A permanently invalid result must still release the session.
				res = initial(j, "INTERRUPTED")
				res.Answer = problemFor(err).Message
				if err := persistResult(s.ctx, save); err != nil {
					log.Printf("interrupt run %s: %v", j.Request.Run, err)
				}
			}
		})
	} else {
		s.signal(key(owner, "device", j.Device))
	}
}

func (s *Server) finish(ctx context.Context, owner string, j job, res response) error {
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		// Serialize completion, cancellation and duplicate device receipts.
		var worker string
		if err := tx.QueryRowContext(ctx, "UPDATE harness_runs SET phase=phase WHERE owner=$1 AND id=$2 RETURNING worker_id", owner, j.Request.Run).Scan(&worker); err != nil {
			return err
		}
		current, err := getJob(ctx, tx, owner, j.Request.Run)
		if err != nil {
			return err
		}
		if current.Device == "" {
			if worker != s.worker || current.Status != "RUNNING" {
				return errExpired
			}
			if err := s.checkInstance(ctx, tx); err != nil {
				return err
			}
		}
		if current.Response != nil && current.Status != "CLAIMED" && current.Status != "RUNNING" {
			return nil
		}
		if current.Status == "CLAIMED" && worker != "" && !current.Cancelled {
			return fail(409, "RUN_ACTIVE", "An exchange is still active")
		}
		return s.finishTx(ctx, tx, owner, current, res)
	})
	if err == nil {
		s.signal(key(owner, "session", j.Request.Session))
		if j.Agent != "" {
			s.signal("evolution-work")
		}
		if j.Device != "" {
			s.signal("personal-work")
		}
	}
	return err
}

// The caller holds the run row until its terminal event and receipt commit.
func (s *Server) finishTx(ctx context.Context, tx *sql.Tx, owner string, j job, res response) error {
	if j.Cancelled {
		res.Status = "CANCELLED"
	}
	if res.Tools == nil {
		res.Tools = []call{}
	}
	_, err := tx.ExecContext(ctx, "UPDATE harness_runs SET phase=$1,response=$2,worker_id='' WHERE owner=$3 AND id=$4", res.Status, jsonString(res), owner, res.Run)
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
	if c.device != "" && j.Device != c.device {
		return nil, sql.ErrNoRows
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
	var j job
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		// A queued run has no worker to finish it. Commit cancellation and
		// its receipt together so a disconnect cannot strand the session.
		if _, err := tx.ExecContext(ctx, "UPDATE harness_runs SET cancelled=true WHERE owner=$1 AND id=$2 AND phase IN ('QUEUED','CLAIMED','RUNNING')", owner, run); err != nil {
			return err
		}
		var err error
		j, err = getJob(ctx, tx, owner, run)
		if err != nil {
			return err
		}
		if j.Status == "QUEUED" {
			return s.finishTx(ctx, tx, owner, j, initial(j, "CANCELLED"))
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.cancelRun(owner, run)
	if j.Status == "QUEUED" {
		s.signal(key(owner, "session", j.Request.Session))
		s.signal("personal-work")
	}
	s.signal(key(owner, "device", j.Device))
	return nil
}

func (s *Server) cancelRun(owner, run string) {
	s.mu.Lock()
	cancel := s.running[key(owner, "run", run)]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
func (s *Server) steer(c *request) (any, error) {
	var b struct {
		InputID, Content string
		Images           []imageRef
		Files            []fileRef
	}
	if err := c.body(&b); err != nil {
		return nil, err
	}
	if b.InputID == "" {
		b.InputID = store.Secret("input_")
	}
	return s.addInput(c.Context(), c.id(), c.PathValue("id"), b.InputID, b.Content, b.Images, b.Files)
}
func (s *Server) addInput(ctx context.Context, owner, run, id, content string, images []imageRef, files []fileRef) (any, error) {
	if !identifier.MatchString(id) || strings.TrimSpace(content) == "" && len(images)+len(files) == 0 {
		return nil, invalid("A valid input and content are required")
	}
	closed := errors.New("input closed")
	status := "REJECTED"
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE harness_runs SET phase=phase WHERE owner=$1 AND id=$2", owner, run); err != nil {
			return err
		}
		j, err := getJob(ctx, tx, owner, run)
		if err != nil {
			return err
		}
		if err := prepareAttachments(ctx, tx, owner, j.Request.Session, images, files); err != nil {
			return err
		}
		value := jsonString(input{Role: "user", Content: content, Images: images, Files: files})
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
			return closed
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO harness_inputs(owner,run,id,body,created_at,applied) SELECT $1,$2,$3,$4,$5,false WHERE NOT EXISTS(SELECT 1 FROM harness_closed_inputs WHERE owner=$1 AND run=$2)", owner, run, id, value, now())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if n == 0 && err == nil {
			return closed
		}
		status = "ACCEPTED"
		return err
	})
	if errors.Is(err, closed) {
		err = nil
	}
	return obj{"inputId": id, "status": status}, err
}
