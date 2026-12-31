package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// Reading context and maintaining knowledge alone do not warrant another model call.
func reviewableAction(c call) bool {
	action := str(c.Arguments, "action")
	switch c.Name {
	case "memory", "skills", "history", "tool_output":
		return false
	case "harness":
		if action != "execute" {
			return false
		}
		_, action, _ = strings.Cut(str(c.Arguments, "operation"), ".")
	}
	switch action {
	case "list", "read", "inspect", "discover", "tools", "tasks", "conversations", "history",
		"skills", "readSkill", "changes", "editKnowledge", "undoKnowledge":
		return false
	}
	return true
}

// Keep every delivered exchange available for follow-ups and manual Review.
// Only finished work enters the automatic queue.
func recordReviewReply(ctx context.Context, tx *sql.Tx, owner, chat, run string, automatic bool) error {
	var root string
	err := tx.QueryRowContext(ctx, `SELECT root FROM harness_problems WHERE owner=$1 AND session=$2 AND answered_run=''
 AND root=COALESCE((SELECT root FROM harness_work_links WHERE owner=$1 AND session=$2 AND member=$3),$3)`, owner, chat, run).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	pending, err := workPending(ctx, tx, owner, chat, root)
	if err != nil || pending {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE harness_problems SET answered_run=$1,reviewed=$2
 WHERE owner=$3 AND session=$4 AND root=$5 AND answered_run=''`, run, !automatic, owner, chat, root)
	return err
}

// Automatic and manual reviews use the same delivery check.
const eligibleReplies = ` FROM harness_problems p
 JOIN harness_conversations c ON c.owner=p.owner AND c.id=p.session
 JOIN harness_inbox i ON i.owner=p.owner AND i.session=p.session AND i.run=p.answered_run
 LEFT JOIN harness_reply_target t ON t.owner=p.owner AND t.id=p.answered_run
 WHERE p.answered_run!='' AND i.status='DONE' AND (t.id IS NULL OR (t.delivered AND t.problem=''))`

// Idle is scoped to the source conversation. A pending check counts as work,
// but a recurring schedule and open task cards without a check do not.
const readyForReview = eligibleReplies + `
 AND NOT p.reviewed
 AND NOT EXISTS (SELECT 1 FROM harness_agent_settings WHERE owner=p.owner AND NOT review)
 AND EXISTS (SELECT 1 FROM harness_agents a WHERE a.owner=c.owner AND a.id=c.agent AND a.enabled)
 AND NOT EXISTS (SELECT 1 FROM harness_inbox i WHERE i.owner=p.owner AND i.session=p.session
   AND i.status IN ('PENDING','RUNNING','WAITING_REPAIR'))
 AND NOT EXISTS (SELECT 1 FROM harness_delegations d WHERE d.owner=p.owner AND d.conversation=p.session)
 AND NOT EXISTS (SELECT 1 FROM harness_tasks t WHERE t.owner=p.owner AND t.conversation=p.session AND t.due>0)
 AND NOT EXISTS (SELECT 1 FROM harness_problems w JOIN harness_reply_target t ON t.owner=w.owner AND t.id=w.answered_run
   WHERE w.owner=p.owner AND w.session=p.session AND NOT t.delivered AND t.attempts<5)
 AND NOT EXISTS (SELECT 1 FROM harness_review_chats r JOIN harness_inbox i ON i.owner=r.owner AND i.session=r.session
   WHERE r.owner=p.owner AND r.source_session=p.session AND i.status IN ('PENDING','RUNNING'))`

func (s *Server) queueReviews(ctx context.Context) error {
	if !learningEnabled() {
		return nil
	}
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var owner, chat string
		err := tx.QueryRowContext(ctx, "SELECT p.owner,p.session"+readyForReview+
			" ORDER BY p.created,p.root LIMIT 1").Scan(&owner, &chat)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Match enqueue's lock, then recheck idle before taking the snapshot.
		// Another replica or a new message may have won the race.
		if _, err := tx.ExecContext(ctx, "UPDATE harness_sessions SET updated_at=updated_at WHERE owner=$1 AND id=$2", owner, chat); err != nil {
			return err
		}
		var root, agent, raw string
		err = tx.QueryRowContext(ctx, `SELECT p.root,c.agent,i.body`+eligibleReplies+`
 AND p.owner=$1 AND p.session=$2 AND EXISTS (SELECT 1`+readyForReview+` AND p.owner=$1 AND p.session=$2)
 ORDER BY i.created DESC LIMIT 1`, owner, chat).Scan(&root, &agent, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		p, err := getProfile(ctx, tx, owner, agent)
		if err != nil {
			return err
		}
		var r receipt
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return err
		}
		if err := queueReview(ctx, tx, owner, p, chat, root, "review_"+root, "AFTER_WORK", r.Model); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE harness_problems SET reviewed=true
 WHERE owner=$1 AND session=$2 AND NOT reviewed AND answered_run<>''`, owner, chat)
		return err
	})
}
