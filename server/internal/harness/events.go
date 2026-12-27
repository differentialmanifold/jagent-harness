package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

type streamEvent struct {
	ID      string `json:"eventId"`
	Session string `json:"sessionId"`
	Run     string `json:"runId"`
	Turn    string `json:"turnId,omitempty"`
	Created string `json:"createdAt"`
	Type    string `json:"type"`
	Payload obj    `json:"payload"`
}

func contextUsage(cfg model.Config, usage *model.Usage) obj {
	return obj{
		"model": cfg.Model, "contextWindowTokens": cfg.Window,
		"inputTokens": usage.Prompt, "outputTokens": usage.Completion, "totalTokens": usage.Total,
	}
}

func addEvent(ctx context.Context, tx *sql.Tx, owner, session, run, turn, kind string, payload obj) error {
	ev := streamEvent{store.Secret("event_"), session, run, turn, stamp(now()), kind, payload}
	// A session row serializes concurrent model deltas and Runner callbacks on both databases.
	if _, err := tx.ExecContext(ctx, "UPDATE harness_sessions SET updated_at=$1 WHERE owner=$2 AND id=$3", now(), owner, session); err != nil {
		return err
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO harness_events(owner,session,seq,run,body) SELECT $1,$2,COALESCE(MAX(seq),0)+1,$3,$4 FROM harness_events WHERE owner=$1 AND session=$2 RETURNING seq`, owner, session, run, jsonString(ev)).Scan(&seq); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO harness_event_cursor(owner,session,id,seq) VALUES($1,$2,$3,$4)", owner, session, ev.ID, seq)
	return err
}
func (s *Server) event(ctx context.Context, owner string, j job, turn, kind string, payload obj) error {
	return s.recordEvents(ctx, owner, j, []streamEvent{{Turn: turn, Type: kind, Payload: payload}})
}

func (s *Server) recordEvents(ctx context.Context, owner string, j job, events []streamEvent) error {
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		for _, event := range events {
			if err := addEvent(ctx, tx, owner, j.Request.Session, j.Request.Run, event.Turn, event.Type, event.Payload); err != nil {
				return err
			}
		}
		if j.executing {
			return s.checkRun(ctx, tx, owner, j.Request.Run)
		}
		return nil
	})
	if err == nil {
		s.signal(key(owner, "session", j.Request.Session))
	}
	return err
}
func (s *Server) events(ctx context.Context, user, session, run string, after int64) ([]streamEvent, int64, error) {
	query := "SELECT seq,body FROM harness_events WHERE owner=$1 AND session=$2 AND seq>$3"
	args := []any{user, session, after}
	if run != "" {
		query += " AND run=$4"
		args = append(args, run)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY seq", args...)
	if err != nil {
		return nil, after, err
	}
	defer rows.Close()
	out := []streamEvent{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&after, &raw); err != nil {
			return nil, after, err
		}
		var ev streamEvent
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			return nil, after, err
		}
		out = append(out, ev)
	}
	return out, after, rows.Err()
}
func startStream(c *request) {
	c.w.Header().Set("Content-Type", "text/event-stream")
	c.w.Header().Set("X-Accel-Buffering", "no")
	c.w.WriteHeader(200)
	http.NewResponseController(c.w).Flush()
}
func send(c *request, name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(c.w, "event: %s\ndata: %s\n\n", name, b); err != nil {
		return err
	}
	return http.NewResponseController(c.w).Flush()
}
func (s *Server) waitEvent(c *request, wake <-chan struct{}, tick <-chan time.Time, stream bool) error {
	select {
	case <-c.Context().Done():
		return c.Context().Err()
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-wake:
		return nil
	case <-tick:
		if stream {
			if _, err := fmt.Fprint(c.w, ": keepalive\n\n"); err != nil {
				return err
			}
			return http.NewResponseController(c.w).Flush()
		}
		return nil
	}
}
func (s *Server) observe(c *request, session, run string, stream bool) (any, error) {
	owner := c.id()
	if stream {
		startStream(c)
	}
	last := int64(0)
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	wake, unsubscribe := s.listen(key(owner, "session", session))
	defer unsubscribe()
	for {
		if err := s.authorize(c, business); err != nil {
			if stream {
				return served, err
			}
			return nil, err
		}
		// Check completion before reading events to deliver the terminal event
		// first. Avoid decoding the entire job (including images) on each delta.
		var result string
		err := s.db.QueryRowContext(c.Context(), "SELECT response FROM harness_runs WHERE owner=$1 AND id=$2 AND session=$3", owner, run, session).Scan(&result)
		if err != nil {
			if stream {
				return served, err
			}
			return nil, err
		}
		if stream {
			events, next, err := s.events(c.Context(), owner, session, run, last)
			if err != nil {
				return served, err
			}
			last = next
			for _, ev := range events {
				if err = send(c, ev.Type, ev); err != nil {
					return served, err
				}
			}
		}
		if result != "" {
			if stream {
				return served, send(c, "response", json.RawMessage(result))
			}
			return json.RawMessage(result), nil
		}
		if err = s.waitEvent(c, wake, timer.C, stream); err != nil {
			return served, err
		}
	}
}
func (s *Server) before(c *request) (any, error) {
	ss, err := getSession(c.Context(), s.db, c.id(), c.PathValue("id"))
	if err != nil {
		return nil, err
	}
	result, _, err := s.eventPage(c.Context(), c.id(), ss, c.URL.Query().Get("before"))
	return result, err
}
func (s *Server) eventPage(ctx context.Context, owner string, ss session, before string) (obj, int64, error) {
	query := "SELECT seq,body FROM harness_events WHERE owner=$1 AND session=$2"
	args := []any{owner, ss.ID}
	if before != "" {
		query += " AND seq < (SELECT seq FROM harness_event_cursor WHERE owner=$1 AND session=$2 AND id=$3)"
		args = append(args, before)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY seq DESC LIMIT 41", args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var last int64
	events := []streamEvent{}
	for rows.Next() {
		var seq int64
		var raw string
		var ev streamEvent
		if err := rows.Scan(&seq, &raw); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			return nil, 0, err
		}
		last = max(last, seq)
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var next any
	if len(events) > 40 {
		events = events[:40]
		next = events[39].ID
	}
	slices.Reverse(events)
	return obj{"session": ss, "events": events, "nextBefore": next}, last, nil
}
func (s *Server) sessionEvents(c *request) (any, error) {
	id := c.PathValue("id")
	ss, err := getSession(c.Context(), s.db, c.id(), id)
	if errors.Is(err, sql.ErrNoRows) {
		startStream(c)
		return served, send(c, "session_missing", obj{"sessionId": id})
	}
	if err != nil {
		return nil, err
	}
	startStream(c)
	query := c.URL.Query()
	chat := query.Get("view") == "chat"
	var last int64
	first := true
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	wake, unsubscribe := s.listen(key(c.id(), "session", id))
	defer unsubscribe()
	for {
		if err = s.authorize(c, business); err != nil {
			return served, err
		}
		if first && chat {
			// Subscribe before taking the cursor. The client loads its chat page
			// after the ready marker, so messages arriving during that read are covered.
			err = s.db.QueryRowContext(c.Context(), "SELECT COALESCE(MAX(seq),0) FROM harness_events WHERE owner=$1 AND session=$2", c.id(), id).Scan(&last)
			if err != nil {
				return served, err
			}
			if err = send(c, "snapshot", obj{}); err != nil {
				return served, err
			}
		} else if first && query.Get("recent") == "true" {
			snap, next, err := s.eventPage(c.Context(), c.id(), ss, "")
			if err != nil {
				return served, err
			}
			last = next
			if err = send(c, "snapshot", snap); err != nil {
				return served, err
			}
		} else {
			events, next, err := s.events(c.Context(), c.id(), id, "", last)
			if err != nil {
				return served, err
			}
			last = next
			if first {
				if err = send(c, "snapshot", obj{"session": ss, "events": events}); err != nil {
					return served, err
				}
			} else {
				for _, ev := range events {
					if err = sendSessionEvent(c, ev, chat); err != nil {
						return served, err
					}
				}
			}
		}
		first = false
		if err = s.waitEvent(c, wake, timer.C, true); err != nil {
			return served, err
		}
	}
}

func sendSessionEvent(c *request, ev streamEvent, chat bool) error {
	if !chat {
		return send(c, "event", ev)
	}
	out := obj{"runId": ev.Run, "type": ev.Type}
	switch ev.Type {
	case "agent_start", "message_start", "model_retry", "message_end", "agent_end", "agent_error", "agent_stopped":
	case "message_update":
		delta := str(ev.Payload, "delta")
		if delta == "" {
			return nil
		}
		out["payload"] = obj{"delta": delta}
	default:
		return nil
	}
	return send(c, "event", out)
}

// Flush the first fragment immediately. Merge consecutive fragments of the
// same kind until the next interval, retry, kind change or end of response.
type deltaBatch struct {
	send func(string, string) error
	kind string
	text strings.Builder
	last time.Time
}

func (b *deltaBatch) add(kind, delta string) error {
	if kind != b.kind {
		if err := b.flush(); err != nil {
			return err
		}
		b.kind = kind
	}
	b.text.WriteString(delta)
	if time.Since(b.last) >= 50*time.Millisecond || b.text.Len() >= 16<<10 {
		return b.flush()
	}
	return nil
}
func (b *deltaBatch) flush() error {
	if b.text.Len() == 0 {
		return nil
	}
	err := b.send(b.kind, b.text.String())
	b.text.Reset()
	b.last = time.Now()
	return err
}
