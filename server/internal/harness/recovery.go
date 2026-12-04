package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

var errCompaction = errors.New("context compaction failed")

const repairSource = "CONTEXT_REPAIR"

func (s *Server) beginRepair(ctx context.Context, owner string, j job, turn string, cause error) error {
	if j.RepairTarget != "" {
		return fmt.Errorf("recovery conversation needs more context: %w", cause)
	}
	if err := s.ensureMain(ctx, owner); err != nil {
		return err
	}
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, err := getAgent(ctx, tx, owner, mainbot)
		if err != nil {
			return err
		}
		if !p.Enabled {
			return errors.New("mainbot is paused; context recovery cannot start")
		}
		// Lock the run before creating the single recovery receipt for this breakpoint.
		if _, err = tx.ExecContext(ctx, "UPDATE harness_runs SET phase=phase WHERE owner=$1 AND id=$2", owner, j.Request.Run); err != nil {
			return err
		}
		var existing bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_context_recoveries WHERE owner=$1 AND run=$2)", owner, j.Request.Run).Scan(&existing); err != nil {
			return err
		}
		if existing {
			return fail(409, "CONTEXT_RECOVERY_FAILED", "Context still cannot fit after mainbot recovery: "+cause.Error())
		}
		conv, err := newConversation(ctx, tx, owner, mainbot, "Context recovery · "+j.Request.Session)
		if err != nil {
			return err
		}
		op := "projects.repairSession"
		if j.Agent != "" {
			op = "agents.repairConversation"
		}
		r := receipt{ID: store.Secret("repair_"), Session: conv.ID, Agent: mainbot, Source: repairSource, Sender: j.Request.Session, Text: fmt.Sprintf("Recover session %s, run %s. %s. List messages with %s using sessionId. For the full text of a message, pass its messageId and search the returned snapshot with tool_output and the target sessionId. Shorten the minimum necessary text using messageId, content and reason. Prefer repetitive tool output. Preserve user instructions, decisions, exact evidence and file references. Finish when ready to retry.", j.Request.Session, j.Request.Run, cause, op)}
		if _, err = tx.ExecContext(ctx, "INSERT INTO harness_context_recoveries(owner,run,session,turn,receipt,chat) VALUES($1,$2,$3,$4,$5,$6)", owner, j.Request.Run, j.Request.Session, turn, r.ID, conv.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_inbox SET status='WAITING_REPAIR' WHERE owner=$1 AND run=$2 AND status='RUNNING'", owner, j.Request.Run); err != nil {
			return err
		}
		if err = enqueue(ctx, tx, owner, r); err != nil {
			return err
		}
		return addEvent(ctx, tx, owner, j.Request.Session, j.Request.Run, turn, "context_recovery_start", obj{"recoverySessionId": conv.ID, "reason": cause.Error()})
	})
	if err == nil {
		s.signal("personal-work")
	}
	return err
}

func (s *Server) waitRepair(ctx context.Context, owner string, j job) error {
	for {
		wake := s.listen("personal-work")
		var state, problem string
		var enabled bool
		err := s.db.QueryRowContext(ctx, "SELECT i.status,i.error,a.enabled FROM harness_context_recoveries c JOIN harness_inbox i ON i.owner=c.owner AND i.id=c.receipt JOIN harness_agents a ON a.owner=i.owner AND a.id=i.agent WHERE c.owner=$1 AND c.run=$2", owner, j.Request.Run).Scan(&state, &problem, &enabled)
		if err != nil {
			return err
		}
		switch state {
		case "DONE":
			if j.Agent == "" {
				return nil
			}
			_, err = s.db.ExecContext(ctx, "UPDATE harness_inbox SET status='RUNNING' WHERE owner=$1 AND run=$2 AND status='WAITING_REPAIR'", owner, j.Request.Run)
			return err
		case "FAILED":
			return fail(409, "CONTEXT_RECOVERY_FAILED", "mainbot recovery failed: "+problem)
		case "PENDING":
			if !enabled {
				return fail(409, "CONTEXT_RECOVERY_FAILED", "mainbot was paused before recovery could start")
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
		case <-time.After(time.Second):
		}
	}
}

// An automatic recovery is restricted to the assigned session. A manual mainbot
// repair may edit a session of the same user when it has no active run.
func (s *Server) repairHistory(ctx context.Context, owner string, j job, name string, a obj) (any, error) {
	session := str(a, "sessionId")
	if j.RepairTarget != "" && session != j.RepairTarget {
		return nil, invalid("Recovery is assigned to another session")
	}
	var result any
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE harness_sessions SET updated_at=updated_at WHERE owner=$1 AND id=$2", owner, session); err != nil {
			return err
		}
		ss, err := getSession(ctx, tx, owner, session)
		if err != nil {
			return err
		}
		if strings.HasPrefix(ss.Project, "personal_") != (name == "agents.repairConversation") {
			return invalid("Choose the matching Agent or Project repair operation")
		}
		id := str(a, "messageId")
		if id == "" {
			before := asInt(a["beforeSeq"])
			rows, err := tx.QueryContext(ctx, `SELECT m.seq,m.id,x.role,LENGTH(m.body),SUBSTR(m.body,1,480) FROM harness_messages m JOIN harness_message_meta x ON x.owner=m.owner AND x.id=m.id WHERE m.owner=$1 AND m.session=$2 AND ($3=0 OR m.seq<$3) AND m.seq>COALESCE((SELECT seq FROM harness_compactions WHERE owner=$1 AND session=$2),0) ORDER BY m.seq DESC LIMIT 12`, owner, session, before)
			if err != nil {
				return err
			}
			defer rows.Close()
			out := []obj{}
			for rows.Next() {
				var seq, size int64
				var mid, role, preview string
				if err := rows.Scan(&seq, &mid, &role, &size, &preview); err != nil {
					return err
				}
				out = append(out, obj{"seq": seq, "messageId": mid, "role": role, "characters": size, "preview": preview})
			}
			result = out
			return rows.Err()
		}
		var active string
		err = tx.QueryRowContext(ctx, "SELECT id FROM harness_runs WHERE owner=$1 AND session=$2 AND phase IN ('QUEUED','CLAIMED','RUNNING')", owner, session).Scan(&active)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if active != "" || j.RepairTarget != "" {
			var assigned bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_context_recoveries WHERE owner=$1 AND run=$2 AND chat=$3)", owner, active, j.Request.Session).Scan(&assigned); err != nil {
				return err
			}
			if !assigned {
				return fail(409, "RUN_ACTIVE", "Session is executing outside this recovery")
			}
		}
		var body, transcript string
		var seq, cursor int64
		err = tx.QueryRowContext(ctx, `SELECT m.seq,m.body,t.body,COALESCE((SELECT seq FROM harness_compactions WHERE owner=$1 AND session=$2),0) FROM harness_messages m JOIN harness_transcripts t ON t.owner=m.owner AND t.session=m.session AND t.id=m.id WHERE m.owner=$1 AND m.session=$2 AND m.id=$3`, owner, session, id).Scan(&seq, &body, &transcript, &cursor)
		if err != nil {
			return err
		}
		var msg model.Message
		var shown obj
		if err = json.Unmarshal([]byte(body), &msg); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(transcript), &shown); err != nil {
			return err
		}
		original, ok := msg.Content.(string)
		if !ok || original == "" || seq <= cursor || (msg.Role != "tool" && msg.Role != "assistant" && msg.Role != "user") {
			return invalid("Choose an uncompacted message with text")
		}
		ref, err := writeOutput(owner, session, strings.NewReader(original), "")
		if err != nil {
			return err
		}
		content, edit := a["content"].(string)
		if !edit {
			result = ref
			return nil
		}
		reason := strings.TrimSpace(str(a, "reason"))
		if strings.TrimSpace(content) == "" || reason == "" || len(reason) > 1024 {
			return invalid("Provide a shorter result and a reason")
		}
		content += "\nOriginal output: " + str(ref, "outputId")
		if len(content) >= len(original) {
			return invalid("Replacement must reduce the message")
		}
		msg.Content = content
		shown["content"] = content
		if _, err = tx.ExecContext(ctx, "UPDATE harness_messages SET body=$1 WHERE owner=$2 AND session=$3 AND id=$4", jsonString(msg), owner, session, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_transcripts SET body=$1 WHERE owner=$2 AND session=$3 AND id=$4", jsonString(shown), owner, session, id); err != nil {
			return err
		}
		result = obj{"messageId": id, "original": ref, "reason": reason}
		return addEvent(ctx, tx, owner, session, active, "", "context_message_repaired", obj{"message": shown, "original": ref, "reason": reason, "recoverySessionId": j.Request.Session})
	})
	if err == nil {
		s.signal(key(owner, "session", session))
	}
	return result, err
}

// Only checkpoints waiting to retry a model call are restarted. Other in-flight
// runs keep the normal interrupted-run semantics.
func (s *Server) restartContextWaits(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT c.owner,c.run FROM harness_context_recoveries c JOIN harness_runs r ON r.owner=c.owner AND r.id=c.run WHERE r.runner='' AND r.phase='RUNNING'")
	if err != nil {
		return err
	}
	var list [][2]string
	for rows.Next() {
		var item [2]string
		if err = rows.Scan(&item[0], &item[1]); err != nil {
			break
		}
		list = append(list, item)
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, item := range list {
		j, err := getJob(ctx, s.db, item[0], item[1])
		if err != nil {
			return err
		}
		s.startJob(item[0], j)
	}
	return nil
}
