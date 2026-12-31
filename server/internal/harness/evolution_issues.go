package harness

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// Evolution belongs to the deployment. Only a local browser session can
// change its policy or see its private record of investigations.
func (s *Server) evolutionRoutes() {
	for _, path := range []string{"/evolution", "/evolution/issues/{id}"} {
		for _, method := range []string{"GET", "POST"} {
			s.route(method+" "+path, browserOnly, func(c *request) (any, error) {
				if c.id() != "local" {
					return nil, fail(http.StatusForbidden, "LOCAL_ONLY", "Evolution is private to the local account")
				}
				id := c.PathValue("id")
				if method == "GET" {
					return s.evolutionView(c.Context(), id)
				}
				return s.evolutionAction(c, id)
			})
		}
	}
}

type evolutionIssue struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	State       string `json:"state"`
	Occurrences int    `json:"occurrences"`
	Resolution  string `json:"resolution"`
	Created     int64  `json:"createdAt"`
	Updated     int64  `json:"updatedAt"`
}

type evolutionEntry struct {
	ID      string `json:"id"`
	Issue   string `json:"issueId"`
	Author  string `json:"author"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Created int64  `json:"createdAt"`
}

const issueFields = "SELECT id,title,category,state,occurrences,resolution,created,updated FROM harness_evolution_issues"
const entryFields = "SELECT id,issue,author,kind,content,created FROM harness_evolution_entries"

func (i *evolutionIssue) scan(row rowScanner) error {
	return row.Scan(&i.ID, &i.Title, &i.Category, &i.State, &i.Occurrences, &i.Resolution, &i.Created, &i.Updated)
}
func (e *evolutionEntry) scan(row rowScanner) error {
	return row.Scan(&e.ID, &e.Issue, &e.Author, &e.Kind, &e.Text, &e.Created)
}

func evolutionIssues(ctx context.Context, db reader, suffix string) ([]evolutionIssue, error) {
	rows, err := db.QueryContext(ctx, issueFields+" ORDER BY updated DESC,id"+suffix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []evolutionIssue{}
	for rows.Next() {
		var i evolutionIssue
		if err := i.scan(rows); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func evolutionEntries(ctx context.Context, db reader, query string, args ...any) ([]evolutionEntry, error) {
	rows, err := db.QueryContext(ctx, entryFields+" "+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []evolutionEntry{}
	for rows.Next() {
		var e evolutionEntry
		if err := e.scan(rows); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Server) evolutionView(ctx context.Context, id string) (any, error) {
	if id != "" {
		var i evolutionIssue
		if err := i.scan(s.db.QueryRowContext(ctx, issueFields+" WHERE id=$1", id)); err != nil {
			return nil, err
		}
		thread, err := evolutionEntries(ctx, s.db, "WHERE issue=$1 ORDER BY created,id", id)
		return obj{"issue": i, "entries": thread}, err
	}
	var enabled, running, proactive bool
	var retryAt int64
	err := s.db.QueryRowContext(ctx, `SELECT enabled,`+proactiveEnabled+`,retry_at,
	 EXISTS(SELECT 1 FROM harness_inbox WHERE owner='local' AND source='EVOLUTION' AND status='RUNNING')
	 FROM harness_evolution WHERE id=1`).Scan(&enabled, &proactive, &retryAt, &running)
	if err != nil {
		return nil, err
	}
	issues, err := evolutionIssues(ctx, s.db, "")
	if err != nil {
		return nil, err
	}
	activity, err := evolutionEntries(ctx, s.db, "ORDER BY created DESC,id DESC LIMIT 60")
	if err != nil {
		return nil, err
	}
	research, err := evolutionEntries(ctx, s.db, "WHERE issue='' AND kind='research' ORDER BY created DESC,id DESC LIMIT 60")
	return obj{"enabled": enabled, "running": running, "proactive": proactive, "retryAt": retryAt, "issues": issues, "activity": activity, "research": research}, err
}

func createEvolutionIssue(ctx context.Context, tx *sql.Tx, title, category string, count int) (string, error) {
	id := store.Secret("issue_")
	_, err := tx.ExecContext(ctx, `INSERT INTO harness_evolution_issues(id,title,category,state,occurrences,resolution,created,updated)
	 VALUES($1,$2,$3,'OPEN',$4,'',$5,$5)`, id, title, category, count, now())
	return id, err
}

// Keep investigation data out of personal chat, knowledge and normal tool context.
// The shared inbox carries only a pointer to a private entry.
func addEvolutionEntry(ctx context.Context, tx *sql.Tx, issue, author, kind, text string, queue bool) error {
	id := store.Secret("evo_")
	created := now()
	if issue != "" {
		if err := tx.QueryRowContext(ctx, `UPDATE harness_evolution_issues SET updated=CASE WHEN updated>=$1 THEN updated+1 ELSE $1 END
		 WHERE id=$2 RETURNING updated`, created, issue).Scan(&created); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO harness_evolution_entries(id,issue,author,kind,content,created)
	 VALUES($1,$2,$3,$4,$5,$6)`, id, issue, author, kind, text, created)
	if err != nil || !queue {
		return err
	}
	return enqueue(ctx, tx, "local", receipt{ID: id, Agent: primaryAgentID, Session: evolutionSession, Source: evolutionSource})
}

func (s *Server) evolutionAction(c *request, id string) (any, error) {
	var b struct {
		Action, Title, Text string
		Enabled             *bool
		Proactive           bool
	}
	if err := c.body(&b); err != nil {
		return nil, err
	}
	b.Title, b.Text = strings.TrimSpace(b.Title), strings.TrimSpace(b.Text)
	if utf8.RuneCountInString(b.Title) > 160 || utf8.RuneCountInString(b.Text) > 4000 {
		return nil, invalid("Limit titles to 160 characters and text to 4000")
	}
	ctx := c.Context()
	if err := s.ensurePrimaryAgent(ctx, "local"); err != nil {
		return nil, err
	}
	if id == "" && b.Action == "configure" {
		if b.Enabled == nil {
			return nil, invalid("Provide enabled")
		}
		var approved string
		if *b.Enabled {
			client, err := s.selectedModel(ctx, "local", "")
			if err != nil {
				return nil, err
			}
			approved = evolutionModelID(client.Config)
		}
		err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE harness_evolution SET enabled=$1,
			  approved_model=CASE WHEN enabled THEN approved_model ELSE $2 END,
			  study_at=CASE WHEN revision='' AND study_at=0 THEN $3 WHEN revision<>$4 THEN 0 ELSE study_at END,
			  revision=$4 WHERE id=1`, *b.Enabled, approved, now()+evolutionDayMS, s.Source.Digest)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO harness_agent_settings(owner,proactive) VALUES('local',$1)
			  ON CONFLICT(owner) DO UPDATE SET proactive=excluded.proactive`, b.Proactive)
			return err
		})
		if err == nil {
			s.signal("evolution-work")
		}
		return obj{"ok": true}, err
	}
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var enabled bool
		if err := tx.QueryRowContext(ctx, "UPDATE harness_evolution SET enabled=enabled WHERE id=1 RETURNING enabled").Scan(&enabled); err != nil {
			return err
		}
		queue := false
		if id == "" {
			switch b.Action {
			case "create":
				if b.Title == "" || b.Text == "" {
					return invalid("Provide a title and description")
				}
				var err error
				id, err = createEvolutionIssue(ctx, tx, b.Title, "Reported", 1)
				if err != nil {
					return err
				}
				queue = enabled
			case "research", "review":
				if b.Action == "research" && b.Text == "" {
					return invalid("Provide a research question")
				}
				if b.Action == "review" {
					b.Text = "Review unexamined task outcomes."
				}
				queue = true
			default:
				return invalid("Unknown Evolution action")
			}
		} else {
			var state string
			if err := tx.QueryRowContext(ctx, "SELECT state FROM harness_evolution_issues WHERE id=$1", id).Scan(&state); err != nil {
				return err
			}
			next, reason := "", ""
			switch {
			case b.Action == "comment" && b.Text != "":
				queue = enabled && state != "CLOSED"
			case b.Action == "reopen" && state == "CLOSED":
				next = "OPEN"
			case b.Action == "confirm" && state == "OPEN":
				next = "CONFIRMED"
			case b.Action == "dismiss" && state != "CLOSED" && b.Text != "":
				next, reason = "CLOSED", b.Text
			case b.Action == "verify" && state == "CONFIRMED" && b.Text != "":
				next, queue = "VERIFYING", true
			case (b.Action == "investigate" || b.Action == "critique") && state != "CLOSED":
				queue = true
			default:
				return invalid("Invalid issue transition or missing explanation")
			}
			if next != "" {
				if _, err := tx.ExecContext(ctx, "UPDATE harness_evolution_issues SET state=$1,resolution=$2 WHERE id=$3", next, reason, id); err != nil {
					return err
				}
			}
		}
		if queue && !enabled {
			return invalid("Enable Evolution before requesting an investigation")
		}
		return addEvolutionEntry(ctx, tx, id, "You", b.Action, b.Text, queue)
	})
	if err == nil {
		s.signal("personal-work")
	}
	return obj{"ok": true}, err
}
