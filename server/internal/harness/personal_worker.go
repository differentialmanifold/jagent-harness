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

func (s *Server) claimDecision(ctx context.Context, tx *sql.Tx, owner string, r receipt) error {
	// Order a claim against a concurrent Agent pause. The lock ends before model execution.
	res, err := tx.ExecContext(ctx, "UPDATE harness_agents SET enabled=enabled WHERE owner=$1 AND id=$2 AND enabled", owner, r.Agent)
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
	res, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status='RUNNING',worker_id=$3 WHERE owner=$1 AND id=$2 AND status='PENDING'", owner, r.ID, s.worker)
	if err != nil {
		return err
	}
	n, err = res.RowsAffected()
	if n == 0 && err == nil {
		return errDecisionUnavailable
	}
	return err
}

func (s *Server) startPersonal() error {
	ctx := s.ctx
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT owner,id FROM harness_inbox i WHERE status='RUNNING' AND NOT EXISTS(SELECT 1 FROM harness_context_recoveries c WHERE c.owner=i.owner AND c.run=i.run) AND i.worker_id=$1", s.worker)
		if err != nil {
			return err
		}
		type interrupted struct{ owner, id string }
		var jobs []interrupted
		for rows.Next() {
			var v interrupted
			if err = rows.Scan(&v.owner, &v.id); err != nil {
				break
			}
			jobs = append(jobs, v)
		}
		rows.Close()
		if err != nil {
			return err
		}
		if err = rows.Err(); err != nil {
			return err
		}
		for _, v := range jobs {
			r, err := getReceipt(ctx, tx, v.owner, v.id)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status='FAILED',error='Harness restarted during this decision' WHERE owner=$1 AND id=$2", v.owner, v.id); err != nil {
				return err
			}
			if r.Source == repairSource || r.Source == reviewSource || r.Source == dreamSource {
				if r.Source == repairSource {
					r.Run = store.Secret("run_")
				}
				if _, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET run=$1,body=$2,status='PENDING',error='' WHERE owner=$3 AND id=$4", r.Run, jsonString(r), v.owner, r.ID); err != nil {
					return err
				}
				continue
			}
			if r.Source == "LEARNING" {
				continue
			}
			if err = enqueue(ctx, tx, v.owner, receipt{Parent: r.Run, ID: "recovery_" + r.Run, Agent: r.Agent, Session: r.Session, Model: r.Model, Source: "RECOVERY", Text: "The Harness restarted. Inspect the previous decision and any existing Project runs before resuming the goal."}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		cleanup := time.NewTicker(time.Minute)
		defer cleanup.Stop()
		timer := time.NewTicker(time.Second)
		defer timer.Stop()
		checkDue := true
		wake, unsubscribe := s.listen("personal-work")
		defer unsubscribe()
		for {
			if err := s.personalTick(ctx, checkDue); err != nil && ctx.Err() == nil {
				log.Printf("personal worker: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
				checkDue = false
			case <-cleanup.C:
				checkDue = false
				for _, table := range []string{"harness_device_requests", "harness_login_attempts"} {
					if _, err := s.db.ExecContext(ctx, "DELETE FROM "+table+" WHERE expires<=$1", now()); err != nil && ctx.Err() == nil {
						log.Print(err)
					}
				}
			case <-timer.C:
				checkDue = true
			}
		}
	}()
	return nil
}
func (s *Server) personalTick(ctx context.Context, checkDue bool) error {
	var scheduleErr error
	if checkDue {
		// A burst of chat completions should not repeatedly scan the schedules.
		scheduleErr = errors.Join(schedule.DispatchDue(ctx, s.db, time.Now(), learningEnabled(), s.dispatchSchedule), s.dueTasks(ctx))
	}
	if err := s.dispatchProjects(ctx); err != nil {
		return errors.Join(scheduleErr, err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT i.owner,i.id FROM harness_inbox i JOIN harness_agents a ON a.owner=i.owner AND a.id=i.agent AND a.enabled JOIN harness_users u ON u.id=i.owner AND u.active
 WHERE i.status='PENDING'
 AND NOT EXISTS (SELECT 1 FROM harness_inbox x WHERE x.owner=i.owner AND x.session=i.session AND x.status IN ('RUNNING','WAITING_REPAIR'))
 AND i.id=(SELECT x.id FROM harness_inbox x WHERE x.owner=i.owner AND x.session=i.session AND x.status='PENDING' ORDER BY x.created,x.id LIMIT 1)
 ORDER BY CASE WHEN i.source IN ('LEARNING','KNOWLEDGE_REVIEW','WIKI_DREAM') THEN 1 ELSE 0 END,i.created,i.id LIMIT 32`)
	if err != nil {
		return err
	}
	var ready [][2]string
	for rows.Next() {
		var v [2]string
		if err = rows.Scan(&v[0], &v[1]); err != nil {
			break
		}
		ready = append(ready, v)
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	var dispatchErr error
	for _, v := range ready {
		if err := s.dispatchDecision(ctx, v[0], v[1]); err != nil && !errors.Is(err, errDecisionUnavailable) {
			dispatchErr = errors.Join(dispatchErr, err)
		}
	}
	return errors.Join(scheduleErr, dispatchErr, s.queueFinishedReviews(ctx))
}

func (s *Server) dispatchDecision(ctx context.Context, owner, id string) error {
	r, err := getReceipt(ctx, s.db, owner, id)
	if err != nil {
		return err
	}
	if r.Source == reviewSource || r.Source == dreamSource {
		return s.startLearning(ctx, owner, r)
	}
	if r.Source == "LEARNING" {
		// Legacy checkpoints mixed unrelated turns and predate explicit final
		// answers. Keep their audit record without replaying that evidence.
		_, err := s.db.ExecContext(ctx, "UPDATE harness_inbox SET status='DONE',answer='Skipped legacy review without a confirmed problem boundary.' WHERE owner=$1 AND id=$2 AND status='PENDING'", owner, r.ID)
		return err
	}
	msg := r.Text
	if r.Source != "USER" {
		msg = "[" + r.Source + "] " + msg
	}
	j, err := s.enqueueRun(ctx, owner, submission{OriginDevice: r.OriginDevice, Run: r.Run, Session: r.Session, Model: r.Model, Messages: []input{{Role: "user", Content: msg, Images: r.Images}}}, r.Agent, func(tx *sql.Tx) error {
		return s.claimDecision(ctx, tx, owner, r)
	})
	if err != nil {
		return err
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
		} else {
			// Decode the optional explicit reply envelope used for silent background turns.
			candidate := strings.TrimSpace(answer)
			if strings.HasPrefix(candidate, "```json\n") || strings.HasPrefix(candidate, "```\n") {
				_, candidate, _ = strings.Cut(candidate, "\n")
				candidate = strings.TrimSpace(strings.TrimSuffix(candidate, "```"))
			}
			var envelope map[string]json.RawMessage
			if json.Unmarshal([]byte(candidate), &envelope) == nil && envelope["userReply"] != nil {
				var text *string
				if err := json.Unmarshal(envelope["userReply"], &text); err != nil || text == nil && (source == "USER" || source == "FEISHU" || source == "AGENT") {
					status, failure, answer = "FAILED", "Invalid personal Agent reply", ""
				} else if text == nil {
					answer = ""
				} else {
					answer = *text
				}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status=$1,answer=$2,error=$3 WHERE owner=$4 AND run=$5 AND status IN ('RUNNING','WAITING_REPAIR')", status, answer, failure, owner, j.Request.Run)
		if err != nil {
			return err
		}
		if status == "DONE" && source != repairSource {
			if err := updateProblem(ctx, tx, owner, j, result); err != nil {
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
	err := tx.QueryRowContext(ctx, "DELETE FROM harness_delegations WHERE owner=$1 AND run=$2 RETURNING agent,conversation,task", owner, j.Request.Run).Scan(&agent, &session, &task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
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
