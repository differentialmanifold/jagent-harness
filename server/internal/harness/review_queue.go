package harness

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

const reviewSource = "KNOWLEDGE_REVIEW"

// Track work only when its originating conversation has an open user problem.
func linkWork(ctx context.Context, tx *sql.Tx, owner, session, parent, member string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO harness_work_links(owner,session,member,root)
 SELECT $1,$2,$4,p.root FROM harness_problems p WHERE p.owner=$1 AND p.session=$2 AND p.answered_run=''
 AND p.root=COALESCE((SELECT root FROM harness_work_links WHERE owner=$1 AND session=$2 AND member=$3),$3)
 ON CONFLICT(owner,session,member) DO UPDATE SET root=excluded.root`, owner, session, parent, member)
	return err
}

func workPending(ctx context.Context, tx *sql.Tx, owner, session, root string) (bool, error) {
	var pending bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM harness_work_links w WHERE w.owner=$1 AND w.session=$2 AND w.root=$3 AND (
 EXISTS(SELECT 1 FROM harness_delegations d WHERE d.owner=w.owner AND d.run=w.member AND d.conversation=w.session)
 OR EXISTS(SELECT 1 FROM harness_inbox i WHERE i.owner=w.owner AND i.session=w.session AND i.run=w.member AND i.status IN ('PENDING','RUNNING','WAITING_REPAIR'))
 OR EXISTS(SELECT 1 FROM harness_tasks t WHERE t.owner=w.owner AND t.id=w.member AND t.due>0)))
 `, owner, session, root).Scan(&pending)
	return pending, err
}

// A manual review normally targets the latest answered problem; an explicit run may
// select an earlier request or one of its callbacks in the same conversation.
func reviewRequestRoot(ctx context.Context, tx *sql.Tx, owner, agent, session, run string) (string, error) {
	query := `SELECT p.root FROM harness_problems p JOIN harness_conversations c ON c.owner=p.owner AND c.id=p.session
 LEFT JOIN harness_reply_target t ON t.owner=p.owner AND t.id=p.answered_run
 WHERE p.owner=$1 AND p.session=$2 AND c.agent=$3 AND p.answered_run!='' AND (t.id IS NULL OR (t.delivered AND t.problem=''))`
	args := []any{owner, session, agent}
	if run != "" {
		query += " AND (p.root=$4 OR EXISTS(SELECT 1 FROM harness_work_links w WHERE w.owner=p.owner AND w.session=p.session AND w.member=$4 AND w.root=p.root))"
		args = append(args, run)
	}
	query += " ORDER BY (SELECT i.created FROM harness_inbox i WHERE i.owner=p.owner AND i.session=p.session AND i.run=p.answered_run) DESC LIMIT 1"
	var root string
	err := tx.QueryRowContext(ctx, query, args...).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return "", invalid("No delivered final answer for this problem")
	}
	if err != nil {
		return "", err
	}
	return root, nil
}

// Reserve space for the original question and its clarifications even when
// many tool results intervene before the final answer.
func reviewMessages(ctx context.Context, tx *sql.Tx, owner, agent, session, root string) ([]obj, error) {
	if root == "" {
		return nil, invalid("A learning review requires an originating request")
	}
	const fields = `SELECT m.id,m.session,m.created_at,m.seq,m.body,COALESCE(t.body,'') FROM harness_messages m
 LEFT JOIN harness_message_meta x ON x.owner=m.owner AND x.id=m.id
 LEFT JOIN harness_transcripts t ON x.role='tool' AND x.outcome='SUCCEEDED' AND m.session=$2 AND t.owner=m.owner AND t.session=m.session AND t.id=m.id `
	const scoped = ` WHERE m.owner=$1 AND m.session=$2 AND COALESCE(x.visible,true) AND m.run IN (
 SELECT $3 UNION ALL SELECT member FROM harness_work_links WHERE owner=$1 AND session=$2 AND root=$3) `
	type excerpt struct {
		message      obj
		created, seq int64
	}
	excerpts := map[string]excerpt{}
	read := func(query string, args []any, budget, perMessage int) error {
		rows, err := tx.QueryContext(ctx, fields+query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, sid, raw, transcript string
			var created, seq int64
			if err := rows.Scan(&id, &sid, &created, &seq, &raw, &transcript); err != nil {
				return err
			}
			if _, seen := excerpts[id]; seen {
				continue
			}
			var m model.Message
			if err := json.Unmarshal([]byte(raw), &m); err != nil {
				return err
			}
			content := messageText(m)
			if content == "" {
				continue
			}
			snippet := boundedText(content, min(perMessage, budget))
			message := obj{"messageId": id, "sessionId": sid, "role": m.Role, "content": snippet, "truncated": len(snippet) < len(content)}
			if transcript != "" {
				var meta struct{ SkillPath string }
				if err := json.Unmarshal([]byte(transcript), &meta); err != nil {
					return err
				}
				if meta.SkillPath != "" {
					message["skillPath"] = meta.SkillPath
				}
			}
			excerpts[id] = excerpt{message, created, seq}
			budget -= len(snippet)
			if budget <= 0 {
				break
			}
		}
		return rows.Err()
	}
	args := []any{owner, session, root}
	if err := read("WHERE m.owner=$1 AND m.session=$2 AND m.run=$3 AND COALESCE(x.visible,true) ORDER BY m.seq LIMIT 1", args, 2500, 2500); err != nil {
		return nil, err
	}
	if err := read(scoped+" ORDER BY m.seq DESC LIMIT 24", args, 12000, 2500); err != nil {
		return nil, err
	}
	if err := read(scoped+` AND x.role='user' AND EXISTS(SELECT 1 FROM harness_inbox i
 WHERE i.owner=m.owner AND i.session=m.session AND i.run=m.run AND i.source IN ('USER','FEISHU')) ORDER BY m.seq DESC LIMIT 12`, args, 4000, 800); err != nil {
		return nil, err
	}
	if err := read(`JOIN harness_work_links w ON w.owner=m.owner AND w.member=m.run
 JOIN harness_sessions s ON s.owner=m.owner AND s.id=m.session JOIN harness_projects p ON p.owner=s.owner AND p.id=s.project
 WHERE w.owner=$1 AND w.session=$2 AND w.root=$3 AND p.agent=$4 AND COALESCE(x.visible,true)
 AND NOT EXISTS(SELECT 1 FROM harness_conversations c WHERE c.owner=m.owner AND c.id=m.session)
 ORDER BY m.created_at DESC,m.seq DESC LIMIT 24`, append(args, agent), 6000, 2500); err != nil {
		return nil, err
	}
	ordered := slices.SortedFunc(maps.Values(excerpts), func(a, b excerpt) int {
		return cmp.Or(cmp.Compare(a.created, b.created), cmp.Compare(str(a.message, "sessionId"), str(b.message, "sessionId")), cmp.Compare(a.seq, b.seq))
	})
	messages := make([]obj, 0, len(ordered))
	for _, item := range ordered {
		messages = append(messages, item.message)
	}
	return messages, nil
}

func queueReview(ctx context.Context, tx *sql.Tx, owner string, p agentProfile, session, root, id, trigger, modelID string) error {
	if !learningEnabled() || !p.Enabled {
		return nil
	}
	messages, err := reviewMessages(ctx, tx, owner, p.ID, session, root)
	if err != nil {
		return err
	}
	if len(messages) == 0 && trigger != "USER_REQUEST" {
		return nil
	}
	r := receipt{ID: id, Agent: primaryAgentID, Source: reviewSource, Sender: trigger, Model: modelID, Review: &reviewEvidence{Revision: p.Revision, Messages: messages, RootRun: root}}
	return createReviewChat(ctx, tx, owner, p.ID, session, r)
}

func createReviewChat(ctx context.Context, tx *sql.Tx, owner, agent, session string, r receipt) error {
	original, err := getConversation(ctx, tx, owner, agent, session)
	if err != nil {
		return err
	}
	if original.InternalKind != "" {
		if r.Sender == "USER_REQUEST" {
			return invalid("Select an ordinary conversation to review")
		}
		return nil
	}
	title := original.Title
	if r.Review != nil && len(r.Review.Messages) > 0 {
		title = str(r.Review.Messages[0], "content")
		title = boundedText(strings.Join(strings.Fields(title), " "), 100)
	}
	chat, err := newConversation(ctx, tx, owner, primaryAgentID, "Learning review · "+title)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO harness_review_chats(owner,session,agent,source_session) VALUES($1,$2,$3,$4)", owner, chat.ID, agent, session); err != nil {
		return err
	}
	r.Session = chat.ID
	r.Text = "Review " + original.Title + " (" + session + ") for " + agent + "."
	if r.Run == "" {
		r.Run = store.Secret("run_")
	}
	if err := enqueue(ctx, tx, owner, r); err != nil {
		return err
	}
	return record(ctx, tx, owner, job{Request: submission{Run: r.Run, Session: r.Session}}, r.Run, model.Message{Role: "user", Content: r.Text}, obj{})
}
