package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/schedule"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

var errDecisionUnavailable = errors.New("decision is no longer ready")

// Recheck the account switches when claiming a previously selected decision.
const learningReady = ` AND (i.source<>'KNOWLEDGE_REVIEW' OR ($4 AND NOT EXISTS (SELECT 1 FROM harness_agent_settings WHERE owner=i.owner AND NOT review)))
 AND (i.source<>'WIKI_DREAM' OR ($4 AND EXISTS (SELECT 1 FROM harness_schedules WHERE owner=i.owner AND agent=i.agent AND id='dream' AND enabled)))`

func (s *Server) claimDecision(ctx context.Context, tx *sql.Tx, owner string, r receipt) error {
	if err := s.checkInstance(ctx, tx); err != nil {
		return err
	}
	// Order a claim against a concurrent Agent pause. The lock ends before model execution.
	res, err := tx.ExecContext(ctx, "UPDATE harness_agents SET enabled=enabled WHERE owner=$1 AND id=$2 AND (enabled OR $3)", owner, r.Agent, r.Source == evolutionSource)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errDecisionUnavailable
	}
	res, err = tx.ExecContext(ctx, "UPDATE harness_inbox AS i SET status='RUNNING',worker_id=$3 WHERE owner=$1 AND id=$2 AND status='PENDING' AND run=$5"+learningReady, owner, r.ID, s.worker, learningEnabled(), r.Run)
	if err != nil {
		return err
	}
	n, err = res.RowsAffected()
	if n == 0 && err == nil {
		return errDecisionUnavailable
	}
	return err
}

const dispatchBatchSize = 32

// Count a run from dispatch through saving its result.
func (s *Server) startWorker(run func()) {
	s.activeRuns.Add(1)
	s.wg.Go(func() {
		defer s.signal("personal-work")
		defer s.activeRuns.Add(-1)
		run()
	})
}

func (s *Server) startPersonal() {
	ctx := s.ctx
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		cleanup := time.NewTicker(time.Minute)
		defer cleanup.Stop()
		timer := time.NewTicker(time.Second)
		defer timer.Stop()
		evolve, quit := s.listen("evolution-work")
		defer quit()
		if err := s.recordEvolutionBuild(ctx); err != nil && ctx.Err() == nil {
			log.Printf("record Evolution build: %v", err)
		}
		checkEvolution := true
		checkDue := true
		wake, unsubscribe := s.listen("personal-work")
		defer unsubscribe()
		for {
			if checkEvolution {
				if err := s.queueEvolution(ctx); err != nil && ctx.Err() == nil {
					log.Printf("queue Evolution: %v", err)
				}
				checkEvolution = false
			}
			if err := s.personalTick(ctx, checkDue); err != nil && ctx.Err() == nil {
				log.Printf("personal worker: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
				checkDue = false
			case <-evolve:
				checkEvolution, checkDue = true, false
			case <-cleanup.C:
				checkEvolution = true
				checkDue = false
				for _, table := range []string{"harness_device_requests", "harness_feishu_requests", "harness_login_attempts"} {
					if _, err := s.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE expires<=$1", now()); err != nil && ctx.Err() == nil {
						log.Print(err)
					}
				}
			case <-timer.C:
				checkDue = true
			}
		}
	}()
}
func (s *Server) personalTick(ctx context.Context, checkDue bool) error {
	var scheduleErr error
	if checkDue {
		// A burst of chat completions should not repeatedly scan the schedules.
		scheduleErr = errors.Join(schedule.DispatchDue(ctx, s.db, time.Now(), learningEnabled(), s.dispatchSchedule), s.dueTasks(ctx))
	}
	return errors.Join(scheduleErr, s.dispatchRuns(ctx), s.queueReviews(ctx))
}

// One dispatcher per replica admits new work. A running conversation can be
// waiting for its own context repair, even when all slots are occupied.
func (s *Server) dispatchRuns(ctx context.Context) error {
	free := s.maxConcurrentRuns - s.activeRuns.Load()
	limit := max(1, min(dispatchBatchSize, free))
	// Keep each conversation in order. Merge at most one batch from each
	// queue, giving chats priority. Within Evolution, manual work goes first.
	rows, err := s.db.QueryContext(ctx, `WITH decisions AS (
 SELECT i.owner,i.id,i.created,
   CASE WHEN i.source='CONTEXT_REPAIR' THEN 0 WHEN i.source IN ('USER','FEISHU') THEN 1
        WHEN i.source IN ('KNOWLEDGE_REVIEW','WIKI_DREAM') THEN 3 WHEN i.source='EVOLUTION' THEN 4 ELSE 2 END AS priority
 FROM harness_inbox i
 JOIN harness_agents a ON a.owner=i.owner AND a.id=i.agent AND (a.enabled OR i.source='EVOLUTION')
 JOIN harness_users u ON u.id=i.owner AND u.active
 WHERE i.status='PENDING' AND ($1 OR i.source='CONTEXT_REPAIR')
 AND (i.source<>'EVOLUTION' OR (i.owner='local' AND EXISTS (SELECT 1 FROM harness_evolution
     WHERE enabled AND retry_at<=$3)))
 `+learningReady+`
 AND NOT EXISTS (SELECT 1 FROM harness_inbox x WHERE x.owner=i.owner AND x.session=i.session AND x.status IN ('RUNNING','WAITING_REPAIR'))
 AND i.id=CASE WHEN i.source='EVOLUTION' THEN (
     SELECT x.id FROM harness_inbox x JOIN harness_evolution_entries e ON e.id=x.id
     WHERE x.owner=i.owner AND x.session=i.session AND x.status='PENDING'
     ORDER BY (e.author='Harness'),x.created,x.id LIMIT 1)
   ELSE (SELECT x.id FROM harness_inbox x WHERE x.owner=i.owner AND x.session=i.session AND x.status='PENDING' ORDER BY x.created,x.id LIMIT 1) END
 ORDER BY priority,i.created,i.owner,i.id LIMIT $2
), projects AS (
 SELECT owner,id,started_at FROM harness_runs
 WHERE $1 AND phase='QUEUED' AND NOT cancelled AND device_id=''
 ORDER BY started_at,owner,id LIMIT $2
)
SELECT owner,id,project FROM (
 SELECT owner,id,false AS project,priority,created FROM decisions
 UNION ALL
 SELECT owner,id,true,2,started_at FROM projects
) ready ORDER BY priority,created,owner,id LIMIT $2`, free > 0, limit, now(), learningEnabled())
	if err != nil {
		return err
	}
	type decision struct{ owner, id string }
	var decisions []decision
	var projects int
	for rows.Next() {
		var d decision
		var project bool
		if err := rows.Scan(&d.owner, &d.id, &project); err != nil {
			rows.Close()
			return err
		}
		if project {
			projects++
		} else {
			decisions = append(decisions, d)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var dispatchErr error
	for _, d := range decisions {
		if err := s.dispatchDecision(ctx, d.owner, d.id); err != nil && !errors.Is(err, errDecisionUnavailable) {
			dispatchErr = errors.Join(dispatchErr, err)
		}
	}
	dispatchErr = errors.Join(dispatchErr, s.dispatchProjects(ctx, projects))
	if dispatchErr == nil && len(decisions)+projects == dispatchBatchSize && s.activeRuns.Load() < s.maxConcurrentRuns {
		s.signal("personal-work")
	}
	return dispatchErr
}

func (s *Server) dispatchDecision(ctx context.Context, owner, id string) error {
	r, err := getReceipt(ctx, s.db, owner, id)
	if err != nil {
		return err
	}
	if r.Status != "PENDING" {
		return nil
	}
	if r.Source == reviewSource || r.Source == dreamSource || r.Source == evolutionSource {
		return s.startLearning(ctx, owner, r)
	}
	msg := r.Text
	if r.Source != "USER" {
		msg = "[" + r.Source + "] " + msg
	}
	j, err := s.enqueueRun(ctx, owner, submission{OriginDevice: r.OriginDevice, Run: r.Run, Session: r.Session, Model: r.Model, Messages: []input{{source: r.Source, Role: "user", Content: msg, Images: r.Images, Files: r.Files}}}, r.Agent, func(tx *sql.Tx) error {
		return s.claimDecision(ctx, tx, owner, r)
	})
	if err != nil {
		// A model may have been removed while this message was queued. A
		// permanent rejection must not occupy a slot in every replica's batch.
		var p *problem
		if !errors.As(err, &p) || p.Status != 400 {
			return err
		}
		defer s.signal("evolution-work")
		return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			res, err := tx.ExecContext(ctx, `UPDATE harness_inbox SET status='FAILED',error=$1
 WHERE owner=$2 AND id=$3 AND run=$4 AND status='PENDING'`, p.Message, owner, id, r.Run)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return err
			}
			failed := job{Agent: r.Agent, Request: submission{Run: r.Run, Session: r.Session}}
			result := initial(failed, "INTERRUPTED")
			result.Answer = p.Message
			return finishDelegation(ctx, tx, owner, failed, result)
		})
	}
	s.startJob(owner, j)
	return nil
}
func (s *Server) onFinished(ctx context.Context, tx *sql.Tx, owner string, j job, result response) error {
	if j.Agent != "" {
		var source string
		err := tx.QueryRowContext(ctx, "SELECT source FROM harness_inbox WHERE owner=$1 AND run=$2", owner, j.Request.Run).Scan(&source)
		if err != nil {
			return err
		}
		status, answer, failure := "DONE", result.Answer, ""
		if result.Status != "COMPLETED" {
			status, failure, answer = "FAILED", answer, ""
		} else if source != "USER" && source != "FEISHU" && source != "AGENT" {
			// Only a background event can request silence. Preserve JSON in ordinary replies.
			var signal map[string]json.RawMessage
			if json.Unmarshal([]byte(answer), &signal) == nil && len(signal) == 1 && string(signal["userReply"]) == "null" {
				answer = ""
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status=$1,worker_id='',answer=$2,error=$3 WHERE owner=$4 AND run=$5 AND status IN ('RUNNING','WAITING_REPAIR')", status, answer, failure, owner, j.Request.Run)
		if err != nil {
			return err
		}
		if learningEnabled() && status == "DONE" && source != repairSource && strings.TrimSpace(answer) != "" {
			automatic := result.executed || source == "PROJECT" || source == "AGENT_REPLY" || source == "CHECK"
			if err := recordReviewReply(ctx, tx, owner, j.Request.Session, j.Request.Run, automatic); err != nil {
				return err
			}
		}
	}
	return finishDelegation(ctx, tx, owner, j, result)
}

// Release the task and workspace reservation in the same transaction that
// delivers the result, including when the previous worker died mid-run.
func finishDelegation(ctx context.Context, tx *sql.Tx, owner string, j job, result response) error {
	var agent, session, task string
	err := tx.QueryRowContext(ctx, "SELECT agent,conversation,task FROM harness_delegations WHERE owner=$1 AND run=$2", owner, j.Request.Run).Scan(&agent, &session, &task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM harness_delegations WHERE owner=$1 AND run=$2", owner, j.Request.Run); err != nil {
		return err
	}
	r := receipt{
		Parent: j.Request.Run, ID: "result_" + j.Request.Run, Agent: agent, Session: session,
		Source: "PROJECT", Model: j.Request.Model, ProjectRun: j.Request.Run, Task: task,
	}
	origin := "Project session"
	if j.Agent != "" {
		r.Source, r.Sender = "AGENT_REPLY", j.Agent
		origin = "Agent " + j.Agent + ", conversation"
	}
	r.Text = fmt.Sprintf("%s %s, run %s finished with %s. Result: %s", origin, j.Request.Session, j.Request.Run, result.Status, result.Answer)
	if len(result.Attachments) > 0 {
		r.Images, err = resolveImages(ctx, tx, owner, j.Request.Session, result.Attachments)
		if err != nil {
			return err
		}
	}
	return enqueue(ctx, tx, owner, r)
}
func (s *Server) dueTasks(ctx context.Context) error {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT owner,id,body FROM harness_tasks WHERE due>0 AND due<=$1 ORDER BY due,owner,id LIMIT 32", now())
		if err != nil {
			return err
		}
		type dueTask struct{ owner, id, raw string }
		var due []dueTask
		for rows.Next() {
			var v dueTask
			if err = rows.Scan(&v.owner, &v.id, &v.raw); err != nil {
				break
			}
			due = append(due, v)
		}
		rows.Close()
		if err != nil {
			return err
		}
		if err = rows.Err(); err != nil {
			return err
		}
		for _, v := range due {
			var task obj
			if err = json.Unmarshal([]byte(v.raw), &task); err != nil {
				return err
			}
			task["nextCheckAt"] = 0
			task["revision"] = asInt(task["revision"]) + 1
			res, err := tx.ExecContext(ctx, "UPDATE harness_tasks SET due=0,revision=$1,body=$2 WHERE owner=$3 AND id=$4 AND revision=$5", task["revision"], jsonString(task), v.owner, v.id, asInt(task["revision"])-1)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			if err = enqueue(ctx, tx, v.owner, receipt{Parent: v.id, ID: store.Secret("check_"), Agent: str(task, "ownerId"), Session: str(task, "conversationId"), Source: "CHECK", Task: v.id, Text: "Scheduled check for task " + v.id, Model: str(task, "modelId")}); err != nil {
				return err
			}
		}
		return nil
	})
}
