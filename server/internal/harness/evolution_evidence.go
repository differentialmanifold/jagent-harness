package harness

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/lib/pq"
)

// A user request, its delegated work and the eventual reply are one outcome.
// Only the opaque ref is usable by the model, never an account or run ID.
type evolutionObservation struct {
	Owner        string         `json:"-"`
	Root         string         `json:"-"`
	Ref          string         `json:"ref"`
	Request      string         `json:"request"`
	Answer       string         `json:"answer"`
	Status       string         `json:"status"`
	DurationMS   int64          `json:"durationMs,omitempty"`
	Projects     map[string]int `json:"projects,omitempty"`
	Agents       map[string]int `json:"agents,omitempty"`
	ToolCalls    int            `json:"toolCalls,omitempty"`
	ToolFailures int            `json:"toolFailures,omitempty"`
	Retries      int            `json:"modelRetries,omitempty"`
	Signals      []string       `json:"signals,omitempty"`
	session      string
	created      int64
}

// Review requires a delivered answer. Evolution must also see work that
// failed before a run existed, a missing answer and exhausted delivery retries.
const evolutionRoot = ` FROM harness_inbox i
WHERE i.source IN ('USER','FEISHU') AND i.status IN ('DONE','FAILED')
 AND NOT EXISTS (SELECT 1 FROM harness_runs r WHERE r.owner=i.owner AND r.id=i.run
   AND (r.cancelled OR r.phase NOT IN ('COMPLETED','INTERRUPTED')))`

const evolutionReady = evolutionRoot + `
 AND NOT EXISTS (SELECT 1 FROM harness_evolution_seen s WHERE s.owner=i.owner AND s.root=i.run)
 AND NOT EXISTS (SELECT 1 FROM harness_reply_target t WHERE t.owner=i.owner AND t.id=i.run AND NOT t.delivered AND t.attempts<5)
 AND NOT EXISTS (SELECT 1 FROM harness_work_links w
   LEFT JOIN harness_delegations d ON d.owner=w.owner AND d.run=w.member
   LEFT JOIN harness_tasks t ON t.owner=w.owner AND t.id=w.member
   LEFT JOIN harness_runs r ON r.owner=w.owner AND r.id=w.member
   LEFT JOIN harness_inbox b ON b.owner=w.owner AND b.run=w.member
   LEFT JOIN harness_reply_target f ON f.owner=b.owner AND f.id=b.run AND b.source<>'AGENT'
   WHERE w.owner=i.owner AND w.session=i.session AND w.root=i.run AND
    (d.run IS NOT NULL OR t.due>0 OR r.phase IN ('QUEUED','CLAIMED','RUNNING')
     OR b.status IN ('PENDING','RUNNING','WAITING_REPAIR') OR (NOT f.delivered AND f.attempts<5)))`

func evolutionCandidates(incidentsOnly bool) string {
	if !incidentsOnly {
		return evolutionReady
	}
	// Start from indexed failures instead of walking every successful chat
	// and its delegated work whenever another message finishes.
	return evolutionReady + ` AND (i.owner,i.run) IN (
	 SELECT f.owner,COALESCE(w.root,f.run) FROM (
	   SELECT owner,run FROM harness_inbox WHERE status='FAILED'
	   UNION ALL SELECT owner,id FROM harness_runs WHERE phase='INTERRUPTED'
	   UNION ALL SELECT owner,id FROM harness_reply_target WHERE NOT delivered AND attempts>=5
	 ) f LEFT JOIN harness_work_links w ON w.owner=f.owner AND w.member=f.run)`
}

func hasEvolutionWork(ctx context.Context, db reader, incidentsOnly bool) (bool, error) {
	var ready bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1"+evolutionCandidates(incidentsOnly)+")").Scan(&ready)
	return ready, err
}

// Project only needed fields from JSON. In particular, tool result bodies,
// attachments, reasoning and injected instructions never enter the evidence.
func evolutionSQL(db reader, query string) string {
	if d, ok := db.(*sql.DB); ok {
		if _, postgres := d.Driver().(*pq.Driver); postgres {
			return strings.NewReplacer("i.body", "(NULLIF(i.body,'')::json)", "e.body", "(e.body::json)", "r.response", "(NULLIF(r.response,'')::json)").Replace(query)
		}
	}
	return query
}

var evolutionSecrets = regexp.MustCompile(`(?i)\b(?:(?:authorization[\s:=]+)?bearer|[a-z0-9_]*(?:password|api[_-]?key|secret|token))\b["']?[\s:=]+(?:"[^"]*"|'[^']*'|[^\s"',}]+)|\b(?:sk-|jhs_|jhu_|jat_|jdp_|jhd_|jha_|ghp_)[a-z0-9_-]+|\b(?:https?|postgres(?:ql)?)://[^/\s@]+@|data:[^;\s]+;base64,\S+`)

func evolutionExcerpt(text string) string {
	return boundedText(evolutionSecrets.ReplaceAllString(strings.TrimSpace(text), "[redacted]"), 1600)
}

const evolutionRequest = `substr(COALESCE(i.body ->> 'text',''),1,1600)`
const evolutionFields = "SELECT i.owner,i.run,i.session,i.created," + evolutionRequest

func (t *evolutionObservation) scan(row rowScanner) error {
	if err := row.Scan(&t.Owner, &t.Root, &t.session, &t.created, &t.Request); err != nil {
		return err
	}
	t.Ref = store.Hash(t.Owner + "\x00" + t.Root)[:16]
	t.Request = evolutionExcerpt(t.Request)
	return nil
}

func (t *evolutionObservation) summarize(ctx context.Context, db reader) error {
	_, err := t.outcome(ctx, db, false)
	t.Request, t.Answer = boundedText(t.Request, 480), boundedText(t.Answer, 480)
	return err
}

func evolutionStoredObservation(ctx context.Context, db reader, owner, root string) (evolutionObservation, error) {
	var t evolutionObservation
	query := evolutionFields + evolutionRoot + " AND i.owner=$1 AND i.run=$2"
	if err := t.scan(db.QueryRowContext(ctx, evolutionSQL(db, query), owner, root)); err != nil {
		return t, err
	}
	err := t.summarize(ctx, db)
	return t, err
}

func evolutionObservations(ctx context.Context, db reader, limit int, incidentsOnly bool) ([]evolutionObservation, error) {
	if limit < 1 {
		return nil, nil
	}
	// Let the oldest unexamined request choose the conversation. Both
	// successes and failures advance, even while other accounts stay busy.
	var owner, session string
	ready := evolutionCandidates(incidentsOnly)
	first := "SELECT i.owner,i.session" + ready + " ORDER BY i.created,i.owner,i.run LIMIT 1"
	err := db.QueryRowContext(ctx, first).Scan(&owner, &session)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	query := evolutionFields + ready + " AND i.owner=$1 AND i.session=$2 ORDER BY i.created,i.run LIMIT $3"
	rows, err := db.QueryContext(ctx, evolutionSQL(db, query), owner, session, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []evolutionObservation
	for rows.Next() {
		var t evolutionObservation
		if err := t.scan(rows); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range tasks {
		if err := tasks[i].summarize(ctx, db); err != nil {
			return nil, err
		}
	}
	return tasks, nil
}

// Include preceding exchanges as context only. In passive mode the user's
// original request may have succeeded and never needed an investigation.
func evolutionPrior(ctx context.Context, db reader, first evolutionObservation) ([]obj, error) {
	query := "SELECT " + evolutionRequest + `,i.status,substr(i.error,1,512),substr(COALESCE((
	 SELECT b.answer FROM harness_work_links w JOIN harness_inbox b ON b.owner=w.owner AND b.run=w.member
	 WHERE w.owner=i.owner AND w.session=i.session AND w.root=i.run AND b.session=i.session AND b.answer<>''
	 ORDER BY b.created DESC LIMIT 1),i.answer),1,480)` + evolutionRoot + `
	 AND i.owner=$1 AND i.session=$2 AND i.created<$3
	 ORDER BY i.created DESC`
	rows, err := db.QueryContext(ctx, evolutionSQL(db, query), first.Owner, first.session, first.created)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var prior []obj
	for remaining := 4000; remaining > 0 && rows.Next(); {
		var request, status, failure, answer string
		if err := rows.Scan(&request, &status, &failure, &answer); err != nil {
			return nil, err
		}
		turn := obj{"request": boundedText(evolutionExcerpt(request), 480), "answer": boundedText(evolutionExcerpt(answer), 480), "status": status}
		if failure != "" {
			turn["failure"] = evolutionFailure("", failure)
		}
		remaining -= len(jsonString(turn))
		if remaining >= 0 {
			prior = append(prior, turn)
		}
	}
	slices.Reverse(prior)
	return prior, rows.Err()
}

const evolutionWork = `WITH work(run) AS (
 SELECT run FROM harness_inbox WHERE owner=$1 AND session=$2 AND run=$3
 UNION SELECT member FROM harness_work_links WHERE owner=$1 AND session=$2 AND root=$3) `

type evolutionStep struct {
	Source  string         `json:"source"`
	Status  string         `json:"status"`
	Answer  string         `json:"answer,omitempty"`
	Tools   map[string]int `json:"tools,omitempty"`
	Signals []string       `json:"signals,omitempty"`
}

func (t *evolutionObservation) outcome(ctx context.Context, db reader, detailed bool) ([]*evolutionStep, error) {
	query := evolutionWork + `SELECT w.run,COALESCE(i.source,'PROJECT_RUN'),COALESCE(i.status,r.phase),
 substr(COALESCE(i.answer,CASE WHEN r.phase='COMPLETED' AND $4 THEN r.response ->> 'answer' END,''),1,1600),
 substr(COALESCE(i.error,''),1,512),COALESCE(f.delivered AND f.problem='',true)
 FROM work w
 LEFT JOIN harness_inbox i ON i.owner=$1 AND i.run=w.run
 LEFT JOIN harness_runs r ON r.owner=$1 AND r.id=w.run
 LEFT JOIN harness_reply_target f ON f.owner=i.owner AND f.id=i.run AND i.source<>'AGENT'
 WHERE i.source IN ('USER','FEISHU','PROJECT','CHECK','AGENT','AGENT_REPLY','RECOVERY') OR (i.id IS NULL AND r.id IS NOT NULL)
 ORDER BY COALESCE(i.created,r.started_at),w.run`
	rows, err := db.QueryContext(ctx, evolutionSQL(db, query), t.Owner, t.session, t.Root, detailed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var steps []*evolutionStep
	byRun := map[string]*evolutionStep{}
	t.Projects, t.Agents = map[string]int{}, map[string]int{}
	for rows.Next() {
		var run, failure string
		var delivered bool
		s := &evolutionStep{Tools: map[string]int{}}
		if err := rows.Scan(&run, &s.Source, &s.Status, &s.Answer, &failure, &delivered); err != nil {
			return nil, err
		}
		s.Answer = evolutionExcerpt(s.Answer)
		if failure != "" {
			s.Signals = append(s.Signals, evolutionFailure("", failure))
		}
		switch s.Source {
		case "PROJECT_RUN":
			t.Projects[s.Status]++
		case "AGENT":
			t.Agents[s.Status]++
		default:
			t.Status, t.Answer = s.Status, s.Answer
			if !delivered {
				t.Status = "DELIVERY_FAILED"
			} else if s.Status == "DONE" && s.Answer == "" {
				t.Status = "UNANSWERED"
			}
		}
		steps = append(steps, s)
		byRun[run] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := t.events(ctx, db, byRun); err != nil {
		return nil, err
	}
	for _, s := range steps {
		for _, reason := range s.Signals {
			if !slices.Contains(t.Signals, reason) {
				t.Signals = append(t.Signals, reason)
			}
		}
	}
	return steps, nil
}

func (t *evolutionObservation) events(ctx context.Context, db reader, byRun map[string]*evolutionStep) error {
	query := evolutionWork + `SELECT e.run,e.body ->> 'type',e.body ->> 'createdAt',
 e.body -> 'payload' ->> 'status',e.body -> 'payload' ->> 'toolName',
 COALESCE(e.body -> 'payload' ->> 'code',e.body -> 'payload' -> 'message' -> 'metadata' ->> 'code'),
 CASE e.body ->> 'type' WHEN 'context_recovery_start' THEN substr(e.body -> 'payload' ->> 'reason',1,512)
 WHEN 'agent_error' THEN substr(e.body -> 'payload' ->> 'message',1,512)
 WHEN 'message_end' THEN substr(e.body -> 'payload' -> 'message' ->> 'content',1,512) END
 FROM work w JOIN harness_events e ON e.owner=$1 AND e.run=w.run
 WHERE e.body ->> 'type' IN ('agent_end','agent_error','model_retry','tool_execution_end','context_recovery_start')
 OR (e.body ->> 'type'='compaction_end' AND e.body -> 'payload' ->> 'code' <> '')
 OR (e.body ->> 'type'='message_end' AND e.body -> 'payload' -> 'message' -> 'metadata' ->> 'kind'='model_failure')`
	rows, err := db.QueryContext(ctx, evolutionSQL(db, query), t.Owner, t.session, t.Root)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var run, kind string
		var at, status, tool, code, message sql.NullString
		if err := rows.Scan(&run, &kind, &at, &status, &tool, &code, &message); err != nil {
			return err
		}
		s := byRun[run]
		if s == nil {
			continue
		}
		if when, err := time.Parse(time.RFC3339Nano, at.String); err == nil {
			t.DurationMS = max(t.DurationMS, when.UnixMilli()-t.created)
		}
		switch kind {
		case "agent_end":
			continue
		case "tool_execution_end":
			t.ToolCalls++
			if status.String != "SUCCEEDED" {
				t.ToolFailures++
			}
			name := tool.String
			switch name {
			case "read", "ls", "write", "edit", "bash", "find", "grep", "projects", "agents", "tasks", "memory", "harness", "knowledge", "skills", "wiki", "schedules":
			default:
				name = "other"
			}
			if status.String != "SUCCEEDED" {
				name += " failed or unknown"
			}
			s.Tools[name]++
		default:
			if kind == "model_retry" {
				t.Retries++
			}
			reason := evolutionFailure(code.String, message.String)
			if !slices.Contains(s.Signals, reason) {
				s.Signals = append(s.Signals, reason)
			}
		}
	}
	return rows.Err()
}

var evolutionHTTP = regexp.MustCompile(`^model returned HTTP [45][0-9]{2}$`)

func evolutionFailure(code, message string) string {
	switch code {
	case "COMPACTION_EMPTY_RETRY":
		return "empty compaction summary (retry succeeded)"
	case "COMPACTION_EMPTY_FALLBACK":
		return "empty compaction summary (used fallback)"
	case "COMPACTION_FALLBACK":
		return "compaction used fallback"
	case "MODEL_RESPONSE_INTERRUPTED":
		return "stream interrupted"
	case "MODEL_OUTPUT_TRUNCATED", "INVALID_TOOL_JSON", "INVALID_TOOL_ARGUMENT_TYPE":
		return code
	}
	switch {
	case evolutionHTTP.MatchString(message):
		return message
	case strings.HasPrefix(message, "The model reached its output token limit"):
		return "MODEL_OUTPUT_TRUNCATED"
	case strings.HasPrefix(message, "The model returned invalid arguments for "):
		return "invalid tool arguments"
	case strings.HasPrefix(message, "NO_PROGRESS:"):
		return "no progress"
	case strings.HasPrefix(message, "Harness stopped during"):
		return "Harness stopped"
	case strings.Contains(message, "empty compaction summary"):
		return "empty compaction summary"
	case strings.Contains(message, "context compaction failed"):
		return "context compaction failed"
	case strings.Contains(message, "model context limit exceeded") || strings.Contains(message, "Context still cannot fit"):
		return "context limit"
	case strings.Contains(message, "timeout") || strings.Contains(message, "deadline exceeded"):
		return "timeout"
	case message == "EOF" || strings.Contains(message, "unexpected EOF") || message == "provider reported a stream error":
		return "stream interrupted"
	default:
		return "unclassified failure"
	}
}

// Follow-ups can explain an apparent success or reveal a missing requirement.
func evolutionDetails(ctx context.Context, db reader, item evolutionObservation) (any, error) {
	steps, err := item.outcome(ctx, db, true)
	if err != nil {
		return nil, err
	}
	detail := obj{"ref": item.Ref, "steps": steps}
	if len(steps) > 16 {
		detail["omittedSteps"] = len(steps) - 16
		detail["steps"] = append(steps[:1], steps[len(steps)-15:]...)
	}
	for key, clause := range map[string]string{"request": "run=$3", "previousRequest": "created<$3 ORDER BY created DESC", "nextRequest": "created>$3 ORDER BY created"} {
		var arg any = item.created
		if key == "request" {
			arg = item.Root
		}
		query := "SELECT " + evolutionRequest + evolutionRoot + " AND i.owner=$1 AND i.session=$2 AND " + clause + " LIMIT 1"
		var text string
		err := db.QueryRowContext(ctx, evolutionSQL(db, query), item.Owner, item.session, arg).Scan(&text)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if text != "" {
			detail[key] = evolutionExcerpt(text)
		}
	}
	return detail, nil
}
