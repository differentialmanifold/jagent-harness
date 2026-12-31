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

// Project callbacks need their originating user request even when Review is off.
func linkWork(ctx context.Context, tx *sql.Tx, owner, session, parent, member string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO harness_work_links(owner,session,member,root)
 SELECT $1,$2,$4,i.run FROM harness_inbox i WHERE i.owner=$1 AND i.session=$2 AND i.source IN ('USER','FEISHU')
 AND i.run=COALESCE((SELECT root FROM harness_work_links WHERE owner=$1 AND session=$2 AND member=$3),$3)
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

// A manual review uses the latest eligible reply or a specific request or callback.
func reviewRequestRoot(ctx context.Context, tx *sql.Tx, owner, agent, session, run string) (string, error) {
	query := "SELECT p.root" + eligibleReplies + " AND p.owner=$1 AND p.session=$2 AND c.agent=$3"
	args := []any{owner, session, agent}
	if run != "" {
		query += " AND (p.root=$4 OR EXISTS(SELECT 1 FROM harness_work_links w WHERE w.owner=p.owner AND w.session=p.session AND w.member=$4 AND w.root=p.root))"
		args = append(args, run)
	}
	query += " ORDER BY i.created DESC LIMIT 1"
	var root string
	err := tx.QueryRowContext(ctx, query, args...).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return "", invalid("No delivered reply ready for review")
	}
	if err != nil {
		return "", err
	}
	return root, nil
}

// Pin both ends of the request before filling the remaining space with
// related work. A Project or progress message cannot stand in for the reply.
func reviewMessages(ctx context.Context, tx *sql.Tx, owner, agent, session, root string, automatic bool) ([]obj, error) {
	if root == "" {
		return nil, invalid("A learning review requires an originating request")
	}
	const fields = `SELECT m.id,m.session,m.created_at,m.seq,COALESCE(t.body,m.body) FROM harness_messages m
 LEFT JOIN harness_message_meta x ON x.owner=m.owner AND x.id=m.id
 LEFT JOIN harness_transcripts t ON x.role='tool' AND t.owner=m.owner AND t.session=m.session AND t.id=m.id `
	// Include work completed before the final reply, even if that reply was
	// just a follow-up. Manual reviews stay scoped to the selected request.
	const roots = "SELECT p.root" + eligibleReplies + `
 AND p.owner=$1 AND p.session=$2 AND (p.root=$3 OR ($4 AND NOT p.reviewed))`
	const scoped = ` WHERE m.owner=$1 AND m.session=$2 AND COALESCE(x.visible,true) AND m.run IN (
 ` + roots + ` UNION ALL SELECT member FROM harness_work_links WHERE owner=$1 AND session=$2 AND root IN (` + roots + `)) `
	type excerpt struct {
		message      obj
		created, seq int64
	}
	excerpts := map[string]excerpt{}
	read := func(source, query string, args []any, budget int) error {
		rows, err := tx.QueryContext(ctx, fields+query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, sid, raw string
			var created, seq int64
			if err := rows.Scan(&id, &sid, &created, &seq, &raw); err != nil {
				return err
			}
			if _, seen := excerpts[id]; seen {
				continue
			}
			var m struct {
				model.Message
				ToolName, SkillPath, Status string
			}
			if err := json.Unmarshal([]byte(raw), &m); err != nil {
				return err
			}
			message := obj{"messageId": id, "sessionId": sid, "role": m.Role}
			if source != "" {
				message["source"] = source
			}
			if m.Role == "tool" {
				// Pin the result by ID. Only an explicit inspection needs its text.
				message["toolName"], message["status"] = m.ToolName, m.Status
				if sid == session && m.Status == "SUCCEEDED" && m.SkillPath != "" {
					message["skillPath"] = m.SkillPath
				}
			} else {
				content := messageText(m.Message)
				if content == "" {
					continue
				}
				limit := 600
				if source == "request" || source == "reply" {
					limit = 2500
				}
				snippet := boundedText(content, min(limit, budget))
				message["content"], message["truncated"] = snippet, len(snippet) < len(content)
				budget -= len(snippet)
			}
			excerpts[id] = excerpt{message, created, seq}
			if budget <= 0 {
				break
			}
		}
		return rows.Err()
	}
	args := []any{owner, session, root}
	const direct = `WHERE m.owner=$1 AND m.session=$2 AND x.visible AND `
	if err := read("request", direct+"m.run=$3 AND x.role='user' ORDER BY m.seq LIMIT 1", args, 2500); err != nil {
		return nil, err
	}
	if err := read("reply", direct+`x.role='assistant' AND m.run=(
 SELECT answered_run FROM harness_problems WHERE owner=$1 AND session=$2 AND root=$3)
 ORDER BY m.seq DESC LIMIT 1`, args, 2500); err != nil {
		return nil, err
	}
	if len(excerpts) != 2 {
		return nil, nil
	}
	args = append(args, automatic)
	if err := read("", scoped+" ORDER BY m.seq DESC LIMIT 24", args, 12000); err != nil {
		return nil, err
	}
	if err := read("project", `JOIN harness_work_links w ON w.owner=m.owner AND w.member=m.run
 JOIN harness_sessions s ON s.owner=m.owner AND s.id=m.session JOIN harness_projects p ON p.owner=s.owner AND p.id=s.project
 WHERE w.owner=$1 AND w.session=$2 AND w.root IN (`+roots+`) AND p.agent=$5 AND COALESCE(x.visible,true)
 AND NOT EXISTS(SELECT 1 FROM harness_conversations c WHERE c.owner=m.owner AND c.id=m.session)
 ORDER BY m.created_at DESC,m.seq DESC LIMIT 24`, append(args, agent), 6000); err != nil {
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

// History is context, never a citation. A skipped or unresolved review leaves
// the previous boundary intact, even when later messages arrive mid-review.
func priorExchanges(ctx context.Context, tx *sql.Tx, owner, session, root string) ([]obj, error) {
	var start, end int64
	err := tx.QueryRowContext(ctx, `SELECT i.created,COALESCE((
 SELECT prev.created FROM harness_inbox prev
 WHERE prev.owner=i.owner AND prev.session=i.session AND prev.created<i.created
 AND EXISTS (SELECT 1 FROM harness_messages m JOIN harness_message_meta x ON x.owner=m.owner AND x.id=m.id
   WHERE m.owner=prev.owner AND m.session=prev.session AND m.run=prev.run AND x.outcome='REVIEW_RESOLVED')
 ORDER BY prev.created DESC LIMIT 1),0)`+eligibleReplies+`
 AND p.owner=$1 AND p.session=$2 AND p.root=$3`, owner, session, root).Scan(&end, &start)
	if err != nil {
		return nil, err
	}
	const history = `SELECT i.created,p.question,SUBSTR(i.answer,1,600)` + eligibleReplies + `
 AND p.owner=$1 AND p.session=$2 AND i.created>$3 AND i.created<$4 ORDER BY i.created `

	// Reserve the beginning, then fit as many recent exchanges as possible.
	var question, reply string
	err = tx.QueryRowContext(ctx, history+"ASC LIMIT 1", owner, session, start, end).Scan(&start, &question, &reply)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	turns := []obj{{"question": question, "reply": reply}}
	budget := 12000 - len(jsonString(turns))
	rows, err := tx.QueryContext(ctx, history+"DESC", owner, session, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(&start, &question, &reply); err != nil {
			return nil, err
		}
		turn := obj{"question": question, "reply": reply}
		budget -= len(jsonString(turn)) + 1
		if budget < 0 {
			turns[0]["gapAfter"] = true
			break
		}
		turns = append(turns, turn)
	}
	slices.Reverse(turns[1:])
	return turns, rows.Err()
}

func queueReview(ctx context.Context, tx *sql.Tx, owner string, p agentProfile, session, root, id, trigger, modelID string) error {
	if !learningEnabled() || !p.Enabled {
		return nil
	}
	messages, err := reviewMessages(ctx, tx, owner, p.ID, session, root, trigger == "AFTER_WORK")
	if err != nil {
		return err
	}
	if len(messages) == 0 {
		if trigger == "USER_REQUEST" {
			return invalid("Review requires both the request and its reply")
		}
		return nil
	}
	prior, err := priorExchanges(ctx, tx, owner, session, root)
	if err != nil {
		return err
	}
	evidence := &reviewEvidence{Revision: p.Revision, Messages: messages, RootRun: root, Prior: prior}
	r := receipt{ID: id, Agent: primaryAgentID, Source: reviewSource, Sender: trigger, Model: modelID, Review: evidence}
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
