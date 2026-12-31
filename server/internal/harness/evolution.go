package harness

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

const (
	evolutionSource  = "EVOLUTION"
	evolutionSession = "internal_evolution"
	evolutionDayMS   = int64(24 * time.Hour / time.Millisecond)
)

const proactiveEnabled = `EXISTS (SELECT 1 FROM harness_agent_settings WHERE owner='local' AND proactive)`

func (e evolutionEntry) proactive() bool {
	return e.Author == "Harness" && (e.Kind == "review" || e.Kind == "research")
}

// Pin the local model on first use. An ordinary model edit must never
// redirect cross-account evidence to a different provider.
func (s *Server) beginEvolution(ctx context.Context, modelID string, proactive bool) error {
	var approved string
	err := s.db.QueryRowContext(ctx, `UPDATE harness_evolution SET approved_model=CASE WHEN approved_model='' THEN $1 ELSE approved_model END
	 WHERE id=1 AND enabled AND retry_at<=$2 AND (NOT $3 OR `+proactiveEnabled+`) RETURNING approved_model`, modelID, now(), proactive).Scan(&approved)
	if errors.Is(err, sql.ErrNoRows) {
		return errDecisionUnavailable
	}
	if err == nil && modelID != approved {
		return errEvolutionModelChanged
	}
	return err
}

// Check the packaged build once at startup. During a rolling upgrade, old
// and new replicas must not keep scheduling studies of each other's builds.
func (s *Server) recordEvolutionBuild(ctx context.Context) error {
	if s.Source.Digest == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, "UPDATE harness_evolution SET revision=$1,study_at=0 WHERE enabled AND revision<>$1 AND "+proactiveEnabled, s.Source.Digest)
	return err
}

// Pending manual work takes precedence over automatic reviews and research.
func (s *Server) queueEvolution(ctx context.Context) error {
	var proactive bool
	var due int64
	const ready = `SELECT study_at,` + proactiveEnabled + ` FROM harness_evolution WHERE enabled AND retry_at<=$1
	 AND NOT EXISTS(SELECT 1 FROM harness_inbox WHERE owner='local' AND session='internal_evolution'
	   AND status IN ('PENDING','RUNNING'))`
	err := s.db.QueryRowContext(ctx, ready, now()).Scan(&due, &proactive)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	found, err := hasEvolutionWork(ctx, s.db, !proactive)
	if err != nil {
		return err
	}
	kind, text := "review", "Assess a conversation and its task outcomes."
	if !proactive {
		kind, text = "incident", "Investigate a failed request and its related work."
	}
	if !found {
		if !proactive || due > now() {
			return nil
		}
		kind = "research"
		text = "Study a JAgent capability that merits improvement. Build on previous investigations, examine the implementation and identify a concrete next question."
		if due == 0 {
			text = "Review the new JAgent build against prior decisions and confirmed issues. Identify regressions or fixes worth verifying."
		}
	}
	if err := s.ensurePrimaryAgent(ctx, "local"); err != nil {
		return err
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		// Recheck after locking the policy row. Another replica may have queued work.
		if _, err := tx.ExecContext(ctx, "UPDATE harness_evolution SET enabled=enabled WHERE id=1"); err != nil {
			return err
		}
		var current int64
		var active bool
		if err := tx.QueryRowContext(ctx, ready, now()).Scan(&current, &active); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if current != due || active != proactive {
			return nil
		}
		if kind == "research" {
			if _, err := tx.ExecContext(ctx, "UPDATE harness_evolution SET study_at=$1 WHERE id=1", now()+evolutionDayMS); err != nil {
				return err
			}
		}
		return addEvolutionEntry(ctx, tx, "", "Harness", kind, text, true)
	})
}

// A failed provider call leaves the original assignment pending. Never mark
// observations seen until their conclusions and issue history commit together.
func (s *Server) evolve(ctx context.Context, r receipt) {
	// A completed batch may leave more eligible conversations. Reuse the
	// dispatcher so user work can take the next slot before another batch.
	defer s.signal("evolution-work")
	job, err := s.evolutionJob(ctx, r)
	var result evolutionResult
	if err == nil {
		result, err = s.investigate(ctx, &job)
	}
	if s.ctx.Err() != nil {
		return
	}
	// Serialize the commit with settings changes and local issue decisions.
	finish := func(cause error) error {
		return s.finishLearning(s.ctx, "local", r, func(tx *sql.Tx) error {
			var enabled, proactive bool
			var retryAt int64
			if err := tx.QueryRowContext(s.ctx, "UPDATE harness_evolution SET enabled=enabled WHERE id=1 RETURNING enabled,retry_at,"+proactiveEnabled).Scan(&enabled, &retryAt, &proactive); err != nil {
				return err
			}
			if job.modelResponded && retryAt > 0 {
				if err := recordQuotaRecovery(s.ctx, tx, job.modelID, retryAt); err != nil {
					return err
				}
				if _, err := tx.ExecContext(s.ctx, "UPDATE harness_evolution SET retry_at=0 WHERE id=1"); err != nil {
					return err
				}
			}
			state := "PENDING"
			if job.Task.proactive() && !proactive {
				// A disabled study can return to the queue after a crash or provider error.
				state = "DONE"
			} else if enabled && cause == nil {
				if err := job.save(s.ctx, tx, result); err != nil {
					return err
				}
				state = "DONE"
			} else if enabled && !errors.Is(cause, errDecisionUnavailable) {
				if err := pauseEvolution(s.ctx, tx, job.modelID, cause); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(s.ctx, "UPDATE harness_inbox SET status=$1,worker_id='' WHERE owner='local' AND id=$2", state, r.ID)
			return err
		})
	}
	if saveErr := finish(err); saveErr != nil && !errors.Is(saveErr, errExpired) && s.ctx.Err() == nil {
		log.Printf("save Evolution result: %v", saveErr)
		if err == nil {
			if e := finish(saveErr); e != nil && !errors.Is(e, errExpired) {
				log.Printf("requeue Evolution: %v", e)
			}
		}
	}
}

func pauseEvolution(ctx context.Context, tx *sql.Tx, modelID string, cause error) error {
	retry := !errors.Is(cause, errEvolutionModelChanged)
	message := "Evolution paused because the local model changed. Check the default model before enabling Evolution again."
	var retryAt int64
	if retry {
		// Provider errors can contain excerpts or credentials. Show only a known category.
		reason := evolutionFailure("", cause.Error())
		at := now()
		retryAt = at + (15 * time.Minute).Milliseconds()
		var quota *model.RateLimitError
		if errors.As(cause, &quota) {
			reason = "model rate or quota limit"
			var err error
			retryAt, err = quotaRetryAt(ctx, tx, modelID, at, quota.RetryAfter)
			if err != nil {
				return err
			}
			if quota.RetryAfter <= 0 {
				reason += ", estimated wait"
			}
		}
		message = fmt.Sprintf("Investigation interrupted (%s). Work saved for automatic retry at %s.", reason, time.UnixMilli(retryAt).UTC().Format(time.RFC3339))
		log.Printf("Evolution investigation failed (%T): %s", cause, reason)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE harness_evolution SET enabled=$1,retry_at=$2 WHERE id=1", retry, retryAt); err != nil {
		return err
	}
	return addEvolutionEntry(ctx, tx, "", "Evolution", "error", message, false)
}

type evolutionJob struct {
	Task    evolutionEntry
	Issue   *evolutionIssue
	History []evolutionEntry
	Known   []evolutionIssue
	Tasks   []evolutionObservation
	Prior   []obj

	modelID        string
	modelResponded bool
}

// A dismissal or reopening supersedes work queued for the previous discussion.
// Check again at commit time, after the model may have spent minutes working.
func (e evolutionEntry) activeIssue(ctx context.Context, db reader) (*evolutionIssue, error) {
	var issue evolutionIssue
	err := issue.scan(db.QueryRowContext(ctx, issueFields+` WHERE id=$1 AND state<>'CLOSED' AND NOT EXISTS
	 (SELECT 1 FROM harness_evolution_entries WHERE issue=$1 AND kind='reopen' AND created>$2)`, e.Issue, e.Created))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &issue, err
}

func (s *Server) evolutionJob(ctx context.Context, r receipt) (evolutionJob, error) {
	var j evolutionJob
	if err := j.Task.scan(s.db.QueryRowContext(ctx, entryFields+" WHERE id=$1", r.ID)); err != nil {
		return j, err
	}
	var err error
	if j.Task.Issue != "" {
		j.Issue, err = j.Task.activeIssue(ctx, s.db)
		if err != nil || j.Issue == nil {
			return j, err
		}
		// Retain the original report even in a long discussion.
		j.History, err = evolutionEntries(ctx, s.db, `WHERE issue=$1 AND id<>$2 AND (id IN
		 (SELECT id FROM harness_evolution_entries WHERE issue=$1 ORDER BY created DESC LIMIT 16)
		 OR id=(SELECT id FROM harness_evolution_entries WHERE issue=$1 ORDER BY created LIMIT 1))
		 ORDER BY created DESC`, j.Issue.ID, r.ID)
		if err != nil || j.Task.Kind == "critique" {
			return j, err
		}
		// Revisit one concrete example. Deleted conversations stay deleted.
		var owner, root string
		err = s.db.QueryRowContext(ctx, `SELECT owner,root FROM harness_evolution_examples WHERE issue=$1 ORDER BY owner,root LIMIT 1`, j.Issue.ID).Scan(&owner, &root)
		if err == nil {
			var example evolutionObservation
			example, err = evolutionStoredObservation(ctx, s.db, owner, root)
			if err == nil {
				j.Tasks = []evolutionObservation{example}
			}
		}
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return j, err
	}
	j.Known, err = evolutionIssues(ctx, s.db, " LIMIT 32")
	if err != nil {
		return j, err
	}
	if j.Task.Kind == "review" || j.Task.Kind == "incident" {
		j.Tasks, err = evolutionObservations(ctx, s.db, 8, j.Task.Kind == "incident")
		if err == nil && len(j.Tasks) > 0 {
			j.Prior, err = evolutionPrior(ctx, s.db, j.Tasks[0])
		}
	} else {
		j.History, err = evolutionEntries(ctx, s.db, `WHERE issue='' AND kind='research' AND author='Evolution' ORDER BY created DESC,id DESC LIMIT 8`)
	}
	return j, err
}

func (j evolutionJob) save(ctx context.Context, tx *sql.Tx, result evolutionResult) error {
	if j.Task.Issue != "" {
		current, err := j.Task.activeIssue(ctx, tx)
		if err != nil || current == nil || j.Issue == nil {
			return err
		}
		author, kind := "Evolution", "analysis"
		if j.Task.Kind == "critique" {
			author, kind = "Reviewer", "counterargument"
		}
		next, reason := current.State, ""
		if j.Task.Kind == "verify" && current.State == "VERIFYING" {
			// A later comment prevents an automatic close on stale evidence.
			next = "CONFIRMED"
			if result.Decision == "verified" && current.Updated == j.Issue.Updated {
				next, reason = "CLOSED", "Verified. "+result.Summary
			}
		} else if result.Decision == "dismiss" && current.State == "OPEN" && current.Updated == j.Issue.Updated && j.Task.Kind != "critique" && j.Task.Kind != "create" {
			next, reason = "CLOSED", "No action. "+result.Summary
		}
		if next != current.State {
			if _, err := tx.ExecContext(ctx, "UPDATE harness_evolution_issues SET state=$1,resolution=$2 WHERE id=$3", next, reason, current.ID); err != nil {
				return err
			}
		}
		return addEvolutionEntry(ctx, tx, current.ID, author, kind, result.Summary, j.Task.Kind == "critique")
	}
	for _, f := range result.Findings {
		id := f.ID
		if id == "" {
			var err error
			id, err = createEvolutionIssue(ctx, tx, f.Title, f.Category, max(1, len(f.Refs)))
			if err != nil {
				return err
			}
		} else {
			// Record recurrences without overriding a human disposition.
			if _, err := tx.ExecContext(ctx, "UPDATE harness_evolution_issues SET occurrences=occurrences+$1 WHERE id=$2", len(f.Refs), id); err != nil {
				return err
			}
		}
		for _, item := range j.Tasks {
			if !f.cites(item.Ref) {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO harness_evolution_examples(issue,owner,root) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id, item.Owner, item.Root); err != nil {
				return err
			}
		}
		text := fmt.Sprintf("Evidence\n%s\n\nPossible cause\n%s\n\nProposal\n%s\n\nHow to verify\n%s", f.Evidence, f.Cause, f.Proposal, f.Check)
		if err := addEvolutionEntry(ctx, tx, id, "Evolution", "finding", text, false); err != nil {
			return err
		}
	}
	for _, item := range j.Tasks {
		if _, err := tx.ExecContext(ctx, "INSERT INTO harness_evolution_seen(owner,root) VALUES($1,$2) ON CONFLICT DO NOTHING", item.Owner, item.Root); err != nil {
			return err
		}
	}
	return addEvolutionEntry(ctx, tx, "", "Evolution", j.Task.Kind, result.Summary, false)
}
