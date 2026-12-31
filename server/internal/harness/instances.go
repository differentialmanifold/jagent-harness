package harness

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

const heartbeatInterval = 10 * time.Second
const instanceTTL = 30 * time.Second

var errExpired = fail(503, "INSTANCE_EXPIRED", "Harness instance expired")

// All replicas compare heartbeats using the same clock. SQL drivers return
// CURRENT_TIMESTAMP either as a time.Time or a UTC date/time string.
func databaseTime(ctx context.Context, db reader) (int64, error) {
	var stamp string
	if err := db.QueryRowContext(ctx, "SELECT CURRENT_TIMESTAMP").Scan(&stamp); err != nil {
		return 0, err
	}
	return parseTime(stamp)
}
func parseTime(stamp string) (int64, error) {
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		t, err = time.Parse(time.DateTime, stamp)
	}
	return t.UnixMilli(), err
}

func (s *Server) registerInstance(stop context.CancelFunc) error {
	start := time.Now()
	at, err := databaseTime(s.ctx, s.db)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(s.ctx, "INSERT INTO harness_instances(id,heartbeat) VALUES($1,$2)", s.worker, at); err != nil {
		return err
	}

	// Renew independently of the scheduler and recovery work. Stop serving
	// before another replica can take over, even if the DB stops responding.
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer stop()
		timer := time.NewTimer(heartbeatInterval - time.Since(start))
		defer timer.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-timer.C:
			}
			deadline := start.Add(instanceTTL - time.Second)
			if time.Now().After(deadline) {
				return
			}
			next := time.Now()
			ctx, cancel := context.WithDeadline(s.ctx, deadline)
			err := s.heartbeat(ctx)
			cancel()
			if err != nil {
				if s.ctx.Err() != nil {
					return
				}
				log.Printf("heartbeat: %v", err)
				if errors.Is(err, errExpired) || time.Until(deadline) <= time.Second {
					return
				}
				timer.Reset(time.Second)
				continue
			}
			start = next
			timer.Reset(heartbeatInterval - time.Since(start))
		}
	}()
	return nil
}

// Registration is the only INSERT. A delayed heartbeat can never bring a
// retired instance back, even when no other replica has cleaned up its row.
func (s *Server) heartbeat(ctx context.Context) error {
	at, err := databaseTime(ctx, s.db)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE harness_instances SET heartbeat=$1
 WHERE id=$2 AND heartbeat>$3`, at, s.worker, at-instanceTTL.Milliseconds())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return errExpired
	}
	return nil
}

func (s *Server) reconcile(ctx context.Context) error {
	at, err := databaseTime(ctx, s.db)
	if err != nil {
		return err
	}
	if _, err = s.db.ExecContext(ctx, "DELETE FROM harness_instances WHERE heartbeat<=$1", at-instanceTTL.Milliseconds()); err != nil {
		return err
	}
	if err := s.checkInstance(ctx, s.db); err != nil {
		return err
	}
	return errors.Join(s.feishu.elect(ctx), s.recoverRuns(ctx), s.recoverDecisions(ctx))
}

func (s *Server) checkInstance(ctx context.Context, db reader) error {
	return checkHeartbeat(db.QueryRowContext(ctx, "SELECT heartbeat,CURRENT_TIMESTAMP FROM harness_instances WHERE id=$1", s.worker))
}

func checkHeartbeat(row *sql.Row) error {
	var last int64
	var stamp string
	err := row.Scan(&last, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return errExpired
	}
	if err != nil {
		return err
	}
	at, err := parseTime(stamp)
	if err != nil {
		return err
	}
	if last <= at-instanceTTL.Milliseconds() {
		return errExpired
	}
	return nil
}

// Retry only the final database transaction. Each attempt checks ownership
// again, so an ambiguous commit cannot execute the model or tools twice.
func persistResult(ctx context.Context, save func() error) error {
	// Give a database outage one heartbeat lifetime. If heartbeats still
	// work but this result keeps failing, let the caller record a failure.
	deadline := time.Now().Add(instanceTTL)
	for delay := 200 * time.Millisecond; ; delay = min(5*time.Second, 2*delay) {
		err := save()
		var p *problem
		if err == nil || errors.As(err, &p) || errors.Is(err, sql.ErrNoRows) || ctx.Err() != nil || time.Now().After(deadline) {
			return err
		}
		log.Printf("saving result failed, retrying in %v: %v", delay, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// Serialize model commits with recovery. Never hold a transaction while
// waiting for a model or tool. Callbacks from the device use its own claim.
func (s *Server) runTx(ctx context.Context, owner string, j job, fn func(*sql.Tx) error) error {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if j.executing {
			if _, err := tx.ExecContext(ctx, "UPDATE harness_runs SET phase=phase WHERE owner=$1 AND id=$2", owner, j.Request.Run); err != nil {
				return err
			}
			if err := s.checkRun(ctx, tx, owner, j.Request.Run); err != nil {
				return err
			}
		}
		return fn(tx)
	})
}
func (s *Server) checkRun(ctx context.Context, db reader, owner, run string) error {
	return checkHeartbeat(db.QueryRowContext(ctx, `SELECT i.heartbeat,CURRENT_TIMESTAMP FROM harness_runs r
 JOIN harness_instances i ON i.id=r.worker_id WHERE r.owner=$1 AND r.id=$2 AND r.worker_id=$3 AND r.phase IN ('CLAIMED','RUNNING')`, owner, run, s.worker))
}

// Select candidates without holding locks while other replicas are working.
// Every mutation below compares the original owner and state in a transaction.
func (s *Server) recoverBatch(ctx context.Context, query string, handle func(ctx context.Context, owner, id, old string) error) error {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	var batch [][3]string
	for rows.Next() {
		var item [3]string
		if err := rows.Scan(&item[0], &item[1], &item[2]); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var errs error
	for _, item := range batch {
		errs = errors.Join(errs, handle(ctx, item[0], item[1], item[2]))
	}
	return errs
}

func (s *Server) recoverRuns(ctx context.Context) error {
	return s.recoverBatch(ctx, `SELECT owner,id,worker_id FROM harness_runs
 WHERE phase IN ('CLAIMED','RUNNING') AND worker_id<>'' AND worker_id NOT IN (SELECT id FROM harness_instances)
 ORDER BY started_at,owner,id LIMIT 32`, s.recoverRun)
}

func (s *Server) recoverRun(ctx context.Context, owner, id, old string) error {
	var resume *job
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE harness_runs SET worker_id=CASE WHEN phase='CLAIMED' THEN '' ELSE $1 END
 WHERE owner=$2 AND id=$3 AND worker_id=$4 AND phase IN ('RUNNING','CLAIMED')`, s.worker, owner, id, old)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		j, err := getJob(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if j.Status == "CLAIMED" {
			// Only the exchange belonged to the Harness. The device keeps its journal.
			return nil
		}
		if j.Cancelled {
			return s.finishTx(ctx, tx, owner, j, initial(j, "CANCELLED"))
		}
		if j.ResumeContext {
			if _, err := tx.ExecContext(ctx, `UPDATE harness_inbox SET worker_id=$1 WHERE owner=$2 AND run=$3 AND worker_id=$4 AND status IN ('RUNNING','WAITING_REPAIR')`, s.worker, owner, id, old); err != nil {
				return err
			}
			resume = &j
			return nil
		}
		r := initial(j, "INTERRUPTED")
		r.Answer = "Harness stopped during the run"
		if _, err := tx.ExecContext(ctx, `UPDATE harness_runs SET phase='INTERRUPTED',response=$1,pending='[]',worker_id='' WHERE owner=$2 AND id=$3`, jsonString(r), owner, id); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, owner, j.Request.Session, id, "", "agent_error", obj{"status": r.Status, "message": r.Answer, "response": r}); err != nil {
			return err
		}
		return finishDelegation(ctx, tx, owner, j, r)
	})
	if err == nil && resume != nil {
		s.startJob(owner, *resume)
	}
	return err
}

func (s *Server) recoverDecisions(ctx context.Context) error {
	return s.recoverBatch(ctx, `SELECT owner,id,worker_id FROM harness_inbox i
 WHERE status='RUNNING' AND worker_id NOT IN (SELECT id FROM harness_instances)
 AND NOT EXISTS (SELECT 1 FROM harness_runs r WHERE r.owner=i.owner AND r.id=i.run AND r.phase IN ('QUEUED','CLAIMED','RUNNING'))
 ORDER BY created,owner,id LIMIT 32`, s.recoverDecision)
}
func (s *Server) recoverDecision(ctx context.Context, owner, id, old string) error {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE harness_inbox SET status='FAILED',worker_id='',error='Harness stopped during this decision'
 WHERE owner=$1 AND id=$2 AND worker_id=$3 AND status='RUNNING'`, owner, id, old)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		r, err := getReceipt(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		switch r.Source {
		case repairSource, reviewSource, dreamSource, evolutionSource:
			if r.Source == repairSource {
				r.Run = store.Secret("run_")
			}
			_, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET run=$1,body=$2,status='PENDING',error='' WHERE owner=$3 AND id=$4", r.Run, jsonString(r), owner, r.ID)
			return err
		}
		return enqueue(ctx, tx, owner, receipt{Parent: r.Run, ID: "recovery_" + r.Run, Agent: r.Agent, Session: r.Session, Model: r.Model, Source: "RECOVERY", Text: "The previous decision was interrupted. Inspect the saved results and any existing Project runs before resuming the goal."})
	})
}
