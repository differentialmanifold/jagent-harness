package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/schedule"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func (s *Server) scheduleAction(ctx context.Context, owner, agent string, a obj) (any, error) {
	action := str(a, "action")
	if action == "list" {
		return schedule.List(ctx, s.db, owner, agent)
	}
	var spec schedule.Spec
	if action != "delete" {
		task, _ := a["task"].(obj)
		if _, ok := task["enabled"].(bool); !ok {
			return nil, invalid("Specify whether the schedule is enabled")
		}
		decoder := json.NewDecoder(strings.NewReader(jsonString(a["task"])))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&spec); err != nil {
			return nil, invalid("Use title, prompt, cron and enabled to define a schedule")
		}
		spec.Cron = strings.Join(strings.Fields(spec.Cron), " ")
	}
	id := str(a, "id")
	revision := asInt(a["revision"])
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		switch action {
		case "create":
			id = store.Secret("schedule_")
			return schedule.Create(ctx, tx, owner, agent, id, spec, time.Now())
		case "update":
			return schedule.Update(ctx, tx, owner, agent, id, revision, spec, time.Now())
		case "delete":
			return schedule.Delete(ctx, tx, owner, agent, id, revision)
		default:
			return invalid("Unknown schedule operation")
		}
	})
	if errors.Is(err, schedule.ErrInvalid) || errors.Is(err, schedule.ErrBuiltin) {
		return nil, invalid(err.Error())
	}
	if errors.Is(err, schedule.ErrConflict) {
		return nil, fail(409, "REVISION_CONFLICT", err.Error())
	}
	return obj{"id": id}, err
}
func (s *Server) scheduleRoutes() {
	const path = "/personal/agents/{agent}/schedules"
	s.personalRoute("GET "+path, func(c *request, p agentProfile) (any, error) { return schedule.List(c.Context(), s.db, c.id(), p.ID) })
	s.personalRoute("POST "+path, func(c *request, p agentProfile) (any, error) {
		var a obj
		if err := c.body(&a); err != nil {
			return nil, err
		}
		return s.scheduleAction(c.Context(), c.id(), p.ID, a)
	})
}
func (s *Server) dispatchSchedule(ctx context.Context, tx *sql.Tx, exec schedule.Execution) (string, error) {
	task := exec.Task
	chat, err := newConversation(ctx, tx, exec.Owner, exec.Agent, task.Title+" · "+time.Now().Format(time.DateOnly))
	if err != nil {
		return "", err
	}
	r := receipt{ID: store.Secret("scheduled_"), Agent: exec.Agent, Session: chat.ID, Run: store.Secret("run_"), Source: "SCHEDULED", Text: task.Prompt}
	if task.Builtin {
		r.Source = dreamSource
		// Retries resume the original review window, including after a restart.
		r.DreamCutoff = time.Now().UnixMicro()
		if task.RetryAt > 0 {
			previous, err := getReceipt(ctx, tx, exec.Owner, task.LastReceipt)
			if err != nil {
				return "", err
			}
			r.DreamCutoff = previous.DreamCutoff
		}
	}
	if err = enqueue(ctx, tx, exec.Owner, r); err != nil {
		return "", err
	}
	if task.Builtin {
		err = record(ctx, tx, exec.Owner, job{Request: submission{Run: r.Run, Session: r.Session}}, r.Run, model.Message{Role: "user", Content: r.Text}, obj{})
	}
	return r.ID, err
}
func ensureDream(ctx context.Context, tx *sql.Tx, owner string) error {
	return schedule.Create(ctx, tx, owner, primaryAgentID, schedule.DreamID, schedule.Spec{Title: "Dreaming", Prompt: "Curate the shared wiki and preserve broadly applicable principles.", Cron: "0 3 * * *", Enabled: true}, time.Now())
}
