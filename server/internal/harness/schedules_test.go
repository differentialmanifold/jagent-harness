package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/schedule"
)

func TestSchedulesSharedByAgentToolAndConsole(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	const path = "personal/agents/agent_primary/schedules"
	post := func(data obj, want int) {
		t.Helper()
		if code, body := f.bearer(t, "POST", path, jsonString(data)); code != want {
			t.Fatalf("schedule %s: %d %s", data["action"], code, body)
		}
	}
	list := func() []schedule.Task {
		t.Helper()
		code, body := f.bearer(t, "GET", path, "")
		var tasks []schedule.Task
		if code != 200 || json.Unmarshal(body, &tasks) != nil {
			t.Fatalf("list: %d %s", code, body)
		}
		return tasks
	}
	tasks := list()
	if len(tasks) != 1 || !tasks[0].Builtin || tasks[0].Cron != "0 3 * * *" {
		t.Fatalf("default: %+v", tasks)
	}
	dream := tasks[0]
	dream.Enabled = false
	dream.Cron = "0 4 * * MON"
	dream.Title = "Weekly planning principles"
	post(obj{"action": "update", "id": dream.ID, "revision": dream.Revision, "task": dream.Spec}, 200)
	post(obj{"action": "update", "id": dream.ID, "revision": dream.Revision, "task": dream.Spec}, 409)
	post(obj{"action": "delete", "id": dream.ID, "revision": 2}, 400)
	for _, extra := range []obj{{"dailyAt": "04:00"}, {"intervalMinutes": 10}, {"cron": "0 12 * * *", "intervalMinutes": 1}} {
		extra["title"], extra["prompt"], extra["enabled"] = "bad", "unsupported cadence", true
		post(obj{"action": "create", "task": extra}, 400)
	}
	ret, err := f.s.personalTool(ctx, "local", job{Agent: primaryAgentID}, call{Name: "schedules", Arguments: obj{"action": "create", "task": obj{"title": "Check report", "prompt": "Check the current report.", "cron": "*/5 * * * *", "enabled": true}}})
	if err != nil {
		t.Fatal(err)
	}
	id := ret.(obj)["id"].(string)
	tasks = list()
	if len(tasks) != 2 || tasks[1].Enabled || tasks[1].Title != dream.Title || tasks[1].Cron != dream.Cron || tasks[0].ID != id {
		t.Fatalf("persisted schedules: %+v", tasks)
	}
	custom := tasks[0]
	custom.Prompt = "Read the updated report."
	post(obj{"action": "update", "id": id, "revision": custom.Revision, "task": custom.Spec}, 200)
	due := time.UnixMilli(custom.NextAt).Add(17 * time.Minute)
	if err = schedule.DispatchDue(ctx, f.db, due, false, f.s.dispatchSchedule); err != nil {
		t.Fatal(err)
	}
	var rid string
	if err = f.db.QueryRow("SELECT last_receipt FROM harness_schedules WHERE id=$1", id).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	r, err := getReceipt(ctx, f.db, "local", rid)
	if err != nil || r.Source != "SCHEDULED" || r.Agent != primaryAgentID || r.Text != custom.Prompt {
		t.Fatalf("dispatched %+v: %v", r, err)
	}
	tasks = list()
	if tasks[0].NextAt != custom.NextAt+int64(20*time.Minute/time.Millisecond) {
		t.Fatalf("missed intervals replayed or cadence drifted: %+v", tasks[0])
	}
	post(obj{"action": "delete", "id": id, "revision": 2}, 200)
	if tasks = list(); len(tasks) != 1 || !tasks[0].Builtin {
		t.Fatalf("deleted wrong schedule: %+v", tasks)
	}
}

func TestDreamScheduleRetryAndOverlap(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	if err := f.s.ensurePrimaryAgent(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	tasks, err := schedule.List(ctx, f.db, "local", primaryAgentID)
	if err != nil {
		t.Fatal(err)
	}
	due := time.UnixMilli(tasks[0].NextAt)
	var attempts int
	var last string
	var firstCutoff int64
	// Claim the test receipts inside dispatch's transaction so the background
	// worker leaves them alone while this test advances the clock.
	dispatch := func(at time.Time, want int) {
		t.Helper()
		err := schedule.DispatchDue(ctx, f.db, at, true, func(_ context.Context, tx *sql.Tx, e schedule.Execution) (string, error) {
			id, err := f.s.dispatchSchedule(ctx, tx, e)
			if err == nil {
				_, err = tx.Exec("UPDATE harness_inbox SET status='RUNNING',worker_id=$3 WHERE owner=$1 AND id=$2", e.Owner, id, f.s.worker)
			}
			if err == nil {
				attempts++
				last = id
			}
			return id, err
		})
		if err != nil || attempts != want {
			t.Fatalf("dispatch %v: attempts %d, want %d: %v", at, attempts, want, err)
		}
	}
	failed := func(at time.Time) {
		t.Helper()
		r, err := getReceipt(ctx, f.db, "local", last)
		if err != nil {
			t.Fatal(err)
		}
		if firstCutoff == 0 {
			firstCutoff = r.DreamCutoff
		}
		if r.DreamCutoff == 0 || r.DreamCutoff != firstCutoff {
			t.Fatalf("retry lost original cutoff: %d vs %d", r.DreamCutoff, firstCutoff)
		}
		if err = f.s.recordLearningFailure(ctx, "local", r, errors.New("model unavailable"), at); err != nil {
			t.Fatal(err)
		}
	}
	dispatch(due, 1)
	dispatch(due.Add(25*time.Hour), 1)
	failed(due.Add(4 * time.Minute))
	dispatch(due.Add(18*time.Minute), 1)
	dispatch(due.Add(19*time.Minute), 2)
	failed(due.Add(20 * time.Minute))
	dispatch(due.Add(35*time.Minute), 3)
	failed(due.Add(36 * time.Minute))
	dispatch(due.Add(time.Hour), 3)
	next, err := tasks[0].Next(due)
	if err != nil {
		t.Fatal(err)
	}
	dispatch(next, 4)
}
