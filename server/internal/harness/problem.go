package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// This is a terminal reply, so delivering the answer and reporting its scope
// take one model completion, including when the Agent needs clarification.
const problemReplyName = "reply_to_user"

func problemReplyTool(earlier []obj) model.Tool {
	required := []string{"state", "reply"}
	props := obj{
		"state": obj{"type": "string", "enum": []string{"open", "answered"}},
		"reply": obj{"type": "string", "description": "Full user-facing answer in the user's language, with the necessary evidence."},
	}
	if len(earlier) > 0 {
		ids := []string{"new"}
		for _, p := range earlier {
			ids = append(ids, str(p, "problemId"))
		}
		props["problemId"] = obj{"type": "string", "enum": ids, "description": "Select the earlier question this message clarifies or continues. Choose new only for an independent question."}
		required = append(required, "problemId")
	}
	return model.Tool{Name: problemReplyName, Description: "Send the user-facing reply as the sole final action. Choose answered when the original question is resolved, or open for progress, clarification or outstanding work.", Parameters: obj{"type": "object", "required": required, "additionalProperties": false, "properties": props}}
}

func parseProblemReply(call model.Call, tool model.Tool) *problemReply {
	var d problemReply
	if json.Unmarshal([]byte(call.Function.Arguments), &d) != nil || strings.TrimSpace(d.Reply) == "" || (d.State != "open" && d.State != "answered") {
		return nil
	}
	if field, hasEarlier := tool.Parameters["properties"].(obj)["problemId"]; hasEarlier {
		if !slices.Contains(field.(obj)["enum"].([]string), d.ProblemID) {
			return nil
		}
	} else if d.ProblemID != "" {
		return nil
	}
	if d.ProblemID == "new" {
		d.ProblemID = ""
	}
	return &d
}

type problemReply struct {
	State     string `json:"state"`
	Reply     string `json:"reply"`
	ProblemID string `json:"problemId,omitempty"`
}

func (s *Server) openProblems(ctx context.Context, owner, session, run string) ([]obj, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.root,p.question FROM harness_problems p JOIN harness_inbox i ON i.owner=p.owner AND i.session=p.session
 WHERE p.owner=$1 AND p.session=$2 AND i.run=$3 AND i.source IN ('USER','FEISHU') AND p.answered_run='' AND p.created<i.created
 ORDER BY p.created DESC LIMIT 12`, owner, session, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var root, question string
		if err := rows.Scan(&root, &question); err != nil {
			return nil, err
		}
		out = append(out, obj{"problemId": root, "question": question})
	}
	return out, rows.Err()
}

func updateProblem(ctx context.Context, tx *sql.Tx, owner string, j job, res response) error {
	if res.Problem == nil || j.RepairTarget != "" {
		return nil
	}
	chat, run := j.Request.Session, j.Request.Run
	var root string
	err := tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT root FROM harness_work_links WHERE owner=$1 AND session=$2 AND member=$3),$3)", owner, chat, run).Scan(&root)
	if err != nil {
		return err
	}
	var open bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_problems WHERE owner=$1 AND session=$2 AND root=$3 AND answered_run='')", owner, chat, root).Scan(&open); err != nil || !open {
		return err
	}
	if original := res.Problem.ProblemID; original != "" && original != root {
		// Only a fresh direct message can continue another question. A project
		// callback belongs to its original problem, even if the model confuses IDs.
		if root != run {
			return nil
		}
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_problems WHERE owner=$1 AND session=$2 AND root=$3 AND answered_run='')", owner, chat, original).Scan(&open); err != nil || !open {
			return err
		}
		if err = linkWork(ctx, tx, owner, chat, original, run); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_work_links SET root=$1 WHERE owner=$2 AND session=$3 AND root=$4", original, owner, chat, root); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM harness_problems WHERE owner=$1 AND session=$2 AND root=$3", owner, chat, root); err != nil {
			return err
		}
		root = original
	}
	if res.Problem.State != "answered" || strings.TrimSpace(res.Answer) == "" {
		return nil
	}
	pending, err := workPending(ctx, tx, owner, chat, root)
	if err != nil || pending {
		return err
	}
	if err := inheritReply(ctx, tx, owner, root, run); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE harness_problems SET answered_run=$1 WHERE owner=$2 AND session=$3 AND root=$4 AND answered_run=''", run, owner, chat, root)
	return err
}

// Only committed final answers are eligible. External-channel answers must
// also have a successful delivery receipt. A queue failure can be retried
// independently of the originating reply.
func (s *Server) queueFinishedReviews(ctx context.Context) error {
	if !learningEnabled() {
		return nil
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var owner, chat, root, run, agent string
		err := tx.QueryRowContext(ctx, `SELECT p.owner,p.session,p.root,p.answered_run,c.agent FROM harness_problems p
   JOIN harness_conversations c ON c.owner=p.owner AND c.id=p.session
   LEFT JOIN harness_reply_target t ON t.owner=p.owner AND t.id=p.answered_run
   WHERE p.answered_run!='' AND NOT p.reviewed AND (t.id IS NULL OR (t.delivered AND t.problem=''))
   ORDER BY p.created,p.root LIMIT 1`).Scan(&owner, &chat, &root, &run, &agent)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "UPDATE harness_problems SET reviewed=true WHERE owner=$1 AND session=$2 AND root=$3 AND NOT reviewed", owner, chat, root)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		p, err := getProfile(ctx, tx, owner, agent)
		if err != nil {
			return err
		}
		var raw string
		if err := tx.QueryRowContext(ctx, "SELECT body FROM harness_inbox WHERE owner=$1 AND session=$2 AND run=$3", owner, chat, run).Scan(&raw); err != nil {
			return err
		}
		var r receipt
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return err
		}
		return queueReview(ctx, tx, owner, p, chat, root, "review_"+root, "AFTER_WORK", r.Model)
	})
}
