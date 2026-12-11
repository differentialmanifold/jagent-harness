// Package schedule persists recurring agent tasks and reserves their executions.
package schedule

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const DreamID = "dream"

var ErrInvalid = errors.New("provide a title, task instructions and either a daily HH:MM time or an interval of 1–525600 minutes")
var ErrConflict = errors.New("schedule changed; reload before editing")
var ErrBuiltin = errors.New("the built-in Dream schedule can be edited or paused")

type Spec struct {
	Title    string `json:"title"`
	Prompt   string `json:"prompt"`
	DailyAt  string `json:"dailyAt"`
	Interval int    `json:"intervalMinutes"`
	Enabled  bool   `json:"enabled"`
}
type Task struct {
	Spec
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	NextAt   int64  `json:"nextAt"`
	RetryAt  int64  `json:"retryAt,omitempty"`
	Attempts int    `json:"-"`
	Builtin  bool   `json:"builtin"`
}

func (s Spec) Validate() error {
	if strings.TrimSpace(s.Title) == "" || utf8.RuneCountInString(s.Title) > 128 || strings.TrimSpace(s.Prompt) == "" || utf8.RuneCountInString(s.Prompt) > 4000 {
		return ErrInvalid
	}
	if s.DailyAt == "" {
		if s.Interval < 1 || s.Interval > 525600 {
			return ErrInvalid
		}
		return nil
	}
	if _, err := time.Parse("15:04", s.DailyAt); err != nil || len(s.DailyAt) != 5 || s.Interval != 0 {
		return ErrInvalid
	}
	return nil
}
func (s Spec) Next(after time.Time) time.Time {
	if s.Interval > 0 {
		return after.Add(time.Duration(s.Interval) * time.Minute)
	}
	clock, _ := time.Parse("15:04", s.DailyAt)
	next := time.Date(after.Year(), after.Month(), after.Day(), clock.Hour(), clock.Minute(), 0, 0, after.Location())
	if !next.After(after) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

const fields = "id,revision,title,prompt,daily_at,interval_minutes,enabled,next_at,retry_at,attempts"

func scan(row interface{ Scan(...any) error }) (Task, error) {
	var t Task
	err := row.Scan(&t.ID, &t.Revision, &t.Title, &t.Prompt, &t.DailyAt, &t.Interval, &t.Enabled, &t.NextAt, &t.RetryAt, &t.Attempts)
	t.Builtin = t.ID == DreamID
	return t, err
}
func List(ctx context.Context, db *sql.DB, owner, agent string) ([]Task, error) {
	rows, err := db.QueryContext(ctx, "SELECT "+fields+" FROM harness_schedules WHERE owner=$1 AND agent=$2 ORDER BY title,id", owner, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func Create(ctx context.Context, tx *sql.Tx, owner, agent, id string, s Spec, now time.Time) error {
	if err := s.Validate(); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO harness_schedules(owner,agent,id,revision,title,prompt,daily_at,interval_minutes,enabled,next_at)
 VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,$9) ON CONFLICT(owner,agent,id) DO NOTHING`, owner, agent, id, s.Title, s.Prompt, s.DailyAt, s.Interval, s.Enabled, s.Next(now).UnixMilli())
	return err
}
func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrConflict
	}
	return err
}
func Update(ctx context.Context, tx *sql.Tx, owner, agent, id string, rev int64, s Spec, now time.Time) error {
	if err := s.Validate(); err != nil {
		return err
	}
	return changed(tx.ExecContext(ctx, `UPDATE harness_schedules SET title=$1,prompt=$2,next_at=CASE WHEN daily_at=$3 AND interval_minutes=$4 AND enabled=$5 THEN next_at ELSE $6 END,daily_at=$3,interval_minutes=$4,enabled=$5,revision=revision+1,retry_at=CASE WHEN daily_at=$3 AND interval_minutes=$4 AND enabled=$5 THEN retry_at ELSE 0 END,attempts=CASE WHEN daily_at=$3 AND interval_minutes=$4 AND enabled=$5 THEN attempts ELSE 0 END WHERE owner=$7 AND agent=$8 AND id=$9 AND revision=$10`, s.Title, s.Prompt, s.DailyAt, s.Interval, s.Enabled, s.Next(now).UnixMilli(), owner, agent, id, rev))
}
func Delete(ctx context.Context, tx *sql.Tx, owner, agent, id string, rev int64) error {
	if id == DreamID {
		return ErrBuiltin
	}
	return changed(tx.ExecContext(ctx, "DELETE FROM harness_schedules WHERE owner=$1 AND agent=$2 AND id=$3 AND revision=$4", owner, agent, id, rev))
}

type Execution struct {
	Owner, Agent string
	Task         Task
}
type Dispatch func(context.Context, *sql.Tx, Execution) (string, error)

// DispatchDue inserts the receipt and advances the clock in one transaction.
// A missed interval produces one run. A still-active receipt prevents overlap.
func DispatchDue(ctx context.Context, db *sql.DB, now time.Time, dreamEnabled bool, dispatch Dispatch) error {
	const eligible = `enabled AND (next_at<=$1 OR (retry_at>0 AND retry_at<=$1))
 AND (id!='dream' OR $2) AND EXISTS(SELECT 1 FROM harness_users u WHERE u.id=harness_schedules.owner AND u.active)
 AND EXISTS(SELECT 1 FROM harness_agents a WHERE a.owner=harness_schedules.owner AND a.id=harness_schedules.agent AND a.enabled)
 AND NOT EXISTS(SELECT 1 FROM harness_inbox i WHERE i.owner=harness_schedules.owner AND i.id=last_receipt AND i.status IN ('PENDING','RUNNING','WAITING_REPAIR'))`
	rows, err := db.QueryContext(ctx, "SELECT owner,agent,id FROM harness_schedules WHERE "+eligible+" ORDER BY next_at,owner,agent,id LIMIT 32", now.UnixMilli(), dreamEnabled)
	if err != nil {
		return err
	}
	var due [][3]string
	for rows.Next() {
		var ids [3]string
		if err = rows.Scan(&ids[0], &ids[1], &ids[2]); err != nil {
			rows.Close()
			return err
		}
		due = append(due, ids)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	var errs error
	for _, ids := range due {
		run := func() error {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			task, err := scan(tx.QueryRowContext(ctx, "UPDATE harness_schedules SET revision=revision WHERE "+eligible+" AND owner=$3 AND agent=$4 AND id=$5 RETURNING "+fields, now.UnixMilli(), dreamEnabled, ids[0], ids[1], ids[2]))
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			receipt, err := dispatch(ctx, tx, Execution{ids[0], ids[1], task})
			if err != nil {
				return err
			}
			next := task.NextAt
			attempts := task.Attempts + 1
			if next <= now.UnixMilli() {
				attempts = 1
				if task.Interval > 0 {
					period := int64(task.Interval) * 60000
					next += ((now.UnixMilli()-next)/period + 1) * period
				} else {
					next = task.Next(now).UnixMilli()
				}
			}
			_, err = tx.ExecContext(ctx, "UPDATE harness_schedules SET next_at=$1,retry_at=0,attempts=$2,last_receipt=$3 WHERE owner=$4 AND agent=$5 AND id=$6", next, attempts, receipt, ids[0], ids[1], ids[2])
			if err != nil {
				return err
			}
			return tx.Commit()
		}
		errs = errors.Join(errs, run())
	}
	return errs
}
func RetryDream(ctx context.Context, tx *sql.Tx, owner, receipt string, now time.Time) error {
	retry := now.Add(15 * time.Minute).UnixMilli()
	_, err := tx.ExecContext(ctx, "UPDATE harness_schedules SET retry_at=$1 WHERE owner=$2 AND id=$3 AND last_receipt=$4 AND enabled AND attempts BETWEEN 1 AND 2 AND next_at>$1", retry, owner, DreamID, receipt)
	return err
}
