package harness

import (
	"database/sql"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func (s *Server) pollJobs(c *request, id string, active map[string]bool, acceptJobs bool, out obj) error {
	return store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		var cancelled []string
		// Bound the number of SQL parameters even for Runners with many concurrent jobs.
		for batch := range slices.Chunk(slices.Collect(maps.Keys(active)), 256) {
			stopped, err := cancelledRuns(c, tx, id, batch)
			if err != nil {
				return err
			}
			cancelled = append(cancelled, stopped...)
		}
		if len(cancelled) > 0 {
			out["cancelledRuns"] = cancelled
		}
		if !acceptJobs {
			return nil
		}
		rows, err := tx.QueryContext(c.Context(), "SELECT id FROM harness_runs WHERE owner=$1 AND device_id=$2 AND phase IN ('QUEUED','CLAIMED') AND worker_id='' ORDER BY started_at,id", c.id(), id)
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
		if _, err = tx.ExecContext(c.Context(), "UPDATE harness_runs SET phase='CLAIMED' WHERE owner=$1 AND id=$2 AND phase='QUEUED' AND NOT cancelled", c.id(), next); err != nil {
			return err
		}
		j, err := getJob(c.Context(), tx, c.id(), next)
		if err == nil && j.Status == "CLAIMED" {
			out["job"] = j
		}
		return err
	})
}

func cancelledRuns(c *request, tx *sql.Tx, device string, batch []string) ([]string, error) {
	args := []any{c.id(), device}
	bindings := make([]string, len(batch))
	for i, run := range batch {
		args = append(args, run)
		bindings[i] = fmt.Sprintf("$%d", len(args))
	}
	rows, err := tx.QueryContext(c.Context(), `SELECT id FROM harness_runs
		WHERE owner=$1 AND device_id=$2 AND id IN (`+strings.Join(bindings, ",")+`)
		AND (cancelled OR phase NOT IN ('QUEUED','CLAIMED'))`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stopped []string
	for rows.Next() {
		var run string
		if err := rows.Scan(&run); err != nil {
			return nil, err
		}
		stopped = append(stopped, run)
	}
	return stopped, rows.Err()
}

func (s *Server) claimed(c *request, run, session string) (job, error) {
	j, err := getJob(c.Context(), s.db, c.id(), run)
	if err != nil {
		return j, err
	}
	if c.device != j.Device || j.Request.Session != session {
		return j, fail(403, "WRONG_RUNNER", "Job belongs to another device or session")
	}
	return j, nil
}

func (s *Server) runnerChat(c *request) (any, error) {
	var req submission
	if err := c.body(&req); err != nil {
		return nil, err
	}
	j, err := s.claimed(c, req.Run, req.Session)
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
	wake, unsubscribe := s.listen(key(owner, "session", req.Session))
	defer unsubscribe()
	for {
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
			if err := s.authorize(c, deviceOnly); err != nil {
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
	j, err := s.claimed(c, res.Run, res.Session)
	if err != nil {
		return nil, err
	}
	if j.Status == "QUEUED" {
		return nil, fail(409, "JOB_NOT_CLAIMED", "Job is not claimed")
	}
	return obj{"accepted": true}, s.finish(c.Context(), c.id(), j, res)
}

func (s *Server) recoverJob(c *request) (any, error) {
	id := c.device
	run := c.PathValue("run")
	res, err := s.db.ExecContext(c.Context(), `UPDATE harness_runs SET phase='CLAIMED',response='' WHERE owner=$1 AND id=$2 AND device_id=$3 AND pending!='[]' AND phase='INTERRUPTED' AND NOT cancelled`, c.id(), run, id)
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

func (s *Server) runnerEvent(c *request) (any, error) {
	var body struct {
		streamEvent
		Events []streamEvent `json:"events"`
	}
	if err := c.body(&body); err != nil {
		return nil, err
	}
	events := body.Events
	if events == nil {
		events = []streamEvent{body.streamEvent}
	}
	if len(events) == 0 || len(events) > 128 {
		return nil, invalid("Expected 1 to 128 progress events")
	}
	first := events[0]
	j, err := s.claimed(c, first.Run, first.Session)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		if j.Status != "CLAIMED" || event.Run != first.Run || event.Session != first.Session ||
			event.Type != "tool_execution_start" && event.Type != "tool_execution_end" {
			return nil, invalid("Invalid local tool event")
		}
	}
	return obj{"accepted": true}, s.recordEvents(c.Context(), c.id(), j, events)
}
