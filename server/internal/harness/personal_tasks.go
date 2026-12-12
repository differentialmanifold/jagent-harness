package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func (s *Server) promptTasks(ctx context.Context, owner, agent, session string) ([]obj, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT body FROM harness_tasks WHERE owner=$1 AND agent=$2 AND conversation=$3 ORDER BY id", owner, agent, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var raw string
		var task obj
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &task); err != nil {
			return nil, err
		}
		if terminalTask(task) {
			continue
		}
		out = append(out, obj{"id": task["id"], "status": task["status"], "title": boundedText(str(task, "title"), 200)})
		if len(out) == 12 {
			break
		}
	}
	return out, rows.Err()
}

func (s *Server) cards(ctx context.Context, owner, agent string) ([]obj, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT body FROM harness_tasks WHERE owner=$1 AND agent=$2 ORDER BY id", owner, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var raw string
		var task obj
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &task); err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, rows.Err()
}

func (s *Server) taskAction(ctx context.Context, owner string, j job, a obj) (any, error) {
	tasks, err := s.cards(ctx, owner, j.Agent)
	if err != nil {
		return nil, err
	}
	if str(a, "action") == "list" {
		filtered := slices.DeleteFunc(tasks, func(t obj) bool {
			for _, k := range []string{"id", "parentId", "status"} {
				if v, ok := a[k]; ok && v != t[k] {
					return true
				}
			}
			return false
		})
		offset := min(int(max(asInt(a["offset"]), 0)), len(filtered))
		limit := int(asInt(a["limit"]))
		if limit < 1 {
			limit = 50
		}
		return filtered[offset:min(len(filtered), offset+min(100, limit))], nil
	}
	id := str(a, "id")
	task := obj{"ownerId": j.Agent, "conversationId": j.Request.Session, "dependsOn": []string{}, "evidence": []any{}, "nextCheckAt": 0, "status": "TODO"}
	rev := int64(0)
	if id == "" {
		id = store.Secret("task_")
	} else {
		i := slices.IndexFunc(tasks, func(t obj) bool { return t["id"] == id })
		if i < 0 {
			return nil, sql.ErrNoRows
		}
		task = maps.Clone(tasks[i])
		rev = asInt(task["revision"])
		if rev != asInt(a["revision"]) {
			return nil, fail(409, "REVISION_CONFLICT", "Task revision changed")
		}
	}
	for _, k := range []string{"title", "status", "parentId", "dependsOn", "description", "acceptance", "evidence", "progress", "sessionId", "nextCheckAt"} {
		if v, ok := a[k]; ok {
			task[k] = v
		}
	}
	if strings.TrimSpace(str(task, "title")) == "" || !slices.Contains([]string{"TODO", "DOING", "WAITING", "DONE", "CANCELLED"}, str(task, "status")) {
		return nil, invalid("Invalid task title or status")
	}
	byID := map[string]obj{}
	for _, t := range tasks {
		byID[str(t, "id")] = t
	}
	for _, child := range append(stringsFrom(task["dependsOn"]), str(task, "parentId")) {
		if child != "" && (child == id || byID[child] == nil) {
			return nil, invalid("Invalid task relationship")
		}
	}

	task["id"] = id
	task["revision"] = rev + 1
	due := asInt(task["nextCheckAt"])
	if due > 0 && due < time.Now().Add(time.Minute).UnixMilli() {
		return nil, invalid("Schedule a check at least one minute ahead")
	}
	err = store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE harness_agents SET enabled=enabled WHERE owner=$1 AND id=$2", owner, j.Agent); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT id,body FROM harness_tasks WHERE owner=$1 AND agent=$2", owner, j.Agent)
		if err != nil {
			return err
		}
		byID = map[string]obj{}
		for rows.Next() {
			var key, raw string
			var v obj
			if err = rows.Scan(&key, &raw); err != nil {
				break
			}
			if err = json.Unmarshal([]byte(raw), &v); err != nil {
				break
			}
			byID[key] = v
		}
		rows.Close()
		if err != nil {
			return err
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if err := validateTask(ctx, tx, owner, j.Agent, id, task, byID[id], byID); err != nil {
			return err
		}
		if due > 0 {
			if err := linkWork(ctx, tx, owner, j.Request.Session, j.Request.Run, id); err != nil {
				return err
			}
		}
		if err := inheritReply(ctx, tx, owner, j.Request.Run, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO harness_tasks(owner,id,agent,conversation,revision,due,body) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(owner,id) DO UPDATE SET revision=excluded.revision,due=excluded.due,body=excluded.body WHERE harness_tasks.agent=excluded.agent AND harness_tasks.revision=excluded.revision-1`, owner, id, j.Agent, task["conversationId"], rev+1, due, jsonString(task))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if n == 0 {
			return fail(409, "REVISION_CONFLICT", "Task changed")
		}
		return err
	})

	return task, err
}
