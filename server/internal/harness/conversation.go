package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// maxRepairTurns is the diagnostic turn budget for a recovery conversation. A
// tool-bearing reply beyond it fails, but a text-only final reply is allowed.
const maxRepairTurns = 16

func textOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsonString(v)
}
func record(ctx context.Context, tx *sql.Tx, owner string, j job, turn string, m model.Message, details obj) error {
	return recordMessage(ctx, tx, owner, j, turn, contextMessage{Message: m}, details)
}

func recordMessage(ctx context.Context, tx *sql.Tx, owner string, j job, turn string, m contextMessage, details obj) error {
	id := str(details, "messageId")
	if id == "" {
		id = store.Secret("msg_")
	}
	ms := now()
	// The parent row also protects the sequence allocation on PostgreSQL.
	if _, err := tx.ExecContext(ctx, "UPDATE harness_sessions SET updated_at=$1 WHERE owner=$2 AND id=$3", ms, owner, j.Request.Session); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO harness_messages(owner,session,seq,id,run,body,created_at) SELECT $1,$2,COALESCE(MAX(seq),0)+1,$3,$4,$5,$6 FROM harness_messages WHERE owner=$1 AND session=$2`, owner, j.Request.Session, id, j.Request.Run, jsonString(m), ms)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO harness_message_meta(owner,id,turn,role,outcome,visible) VALUES($1,$2,$3,$4,$5,$6)", owner, id, turn, m.Role, str(details, "status"), str(details, "stopReason") != "failed"); err != nil {
		return err
	}
	if images, ok := details["images"].([]imageRef); ok && len(images) > 0 {
		if _, err := tx.ExecContext(ctx, "INSERT INTO harness_message_images(owner,session,id,images) VALUES($1,$2,$3,$4)", owner, j.Request.Session, id, jsonString(images)); err != nil {
			return err
		}
	}
	msg := obj{"messageId": id, "runId": j.Request.Run, "sessionId": j.Request.Session, "turnId": turn, "role": m.Role, "content": m.Content, "createdAt": stamp(ms)}
	if len(m.Files) > 0 {
		msg["files"] = m.Files
	}
	if m.Reasoning != "" {
		msg["reasoningContent"] = m.Reasoning
	}
	if m.CallID != "" {
		msg["toolCallId"] = m.CallID
	}
	for k, v := range details {
		msg[k] = v
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO harness_transcripts(owner,session,id,body) VALUES($1,$2,$3,$4)", owner, j.Request.Session, id, jsonString(msg)); err != nil {
		return err
	}
	return addEvent(ctx, tx, owner, j.Request.Session, j.Request.Run, turn, "message_end", obj{"message": msg})
}
func (s *Server) advance(owner string, j job, in []input) (response, error) {
	result := initial(j, "RUNNING")
	runKey := key(owner, "run", j.Request.Run)
	ctx, cancel := context.WithCancel(s.ctx)
	s.mu.Lock()
	if s.running[runKey] != nil {
		s.mu.Unlock()
		cancel()
		return result, fail(409, "RUN_ACTIVE", "Another exchange is advancing this run")
	}
	s.running[runKey] = cancel
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.running, runKey); s.mu.Unlock(); cancel() }()
	// Keep the device claim across tool calls, but allow only one model exchange.
	if j.Device != "" {
		claim, err := s.db.ExecContext(ctx, `UPDATE harness_runs SET worker_id=$1 WHERE owner=$2 AND id=$3 AND device_id=$4 AND phase='CLAIMED' AND worker_id='' AND EXISTS(SELECT 1 FROM harness_instances WHERE id=$1)`, s.worker, owner, j.Request.Run, j.Device)
		if err != nil {
			return result, err
		}
		if n, _ := claim.RowsAffected(); n != 1 {
			return result, fail(409, "RUN_ACTIVE", "Another exchange is advancing this run")
		}
		defer func() {
			_ = persistResult(s.ctx, func() error {
				_, err := s.db.ExecContext(s.ctx, "UPDATE harness_runs SET worker_id='' WHERE owner=$1 AND id=$2 AND worker_id=$3", owner, j.Request.Run, s.worker)
				return err
			})
		}()
	}
	j.executing = true
	var pending []call
	turn := store.Secret("turn_")
	err := s.runTx(s.ctx, owner, j, func(tx *sql.Tx) error {
		var raw string
		var stopped bool
		if err := tx.QueryRowContext(s.ctx, "SELECT pending,cancelled FROM harness_runs WHERE owner=$1 AND id=$2", owner, j.Request.Run).Scan(&raw, &stopped); err != nil {
			return err
		}
		if len(in) == 0 && j.ResumeContext {
			if stopped {
				result.Status = "CANCELLED"
			}
			return nil
		}
		if err := json.Unmarshal([]byte(raw), &pending); err != nil {
			return err
		}
		if in[0].Role == "user" {
			if stopped {
				result.Status = "CANCELLED"
				return nil
			}
			var exists bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_messages WHERE owner=$1 AND run=$2)", owner, j.Request.Run).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return fail(409, "RUN_STARTED", "Run has already started")
			}
			if err := addEvent(ctx, tx, owner, j.Request.Session, j.Request.Run, turn, "agent_start", obj{}); err != nil {
				return err
			}
			if err := recordInput(ctx, tx, owner, j, turn, in[0]); err != nil {
				return err
			}
		} else {
			for _, m := range in {
				i := slices.IndexFunc(pending, func(p call) bool { return p.ID == m.CallID })
				if m.Role != "tool" || len(m.Files) > 0 || m.Content == nil || i < 0 || !slices.Contains([]string{"SUCCEEDED", "FAILED", "UNKNOWN"}, m.Status) {
					return invalid("Invalid or duplicate tool result")
				}
				used := pending[i]
				if err := registerOutputs(s.ctx, tx, owner, j, m.OutputFiles); err != nil {
					return err
				}
				content, err := boundedOutput(s.ctx, tx, owner, j, used.Name, m.Content)
				if err != nil {
					return err
				}
				m.Content, m.toolName = content, used.Name
				pending = slices.Delete(pending, i, i+1)
				if err := recordInput(s.ctx, tx, owner, j, used.Turn, m); err != nil {
					return err
				}
				if err := addEvent(s.ctx, tx, owner, j.Request.Session, j.Request.Run, used.Turn, "tool_execution_end", obj{"toolCallId": used.ID, "toolName": used.Name, "status": m.Status, "result": m.Content}); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(s.ctx, "UPDATE harness_runs SET pending=$1 WHERE owner=$2 AND id=$3", jsonString(pending), owner, j.Request.Run); err != nil {
				return err
			}
			if stopped {
				result.Status = "CANCELLED"
				return nil
			}
			if len(pending) > 0 {
				result.Status = "REQUIRES_ACTION"
				result.Tools = pending
				return nil
			}
		}
		return s.applyInputs(ctx, tx, owner, j, turn)
	})
	s.signal(key(owner, "session", j.Request.Session))
	if errors.Is(err, context.Canceled) {
		result.Status = "CANCELLED"
		return result, nil
	}
	if err == nil && result.Status == "REQUIRES_ACTION" {
		resources, err := s.projectResources(ctx, owner, j.Request.Session)
		if err != nil {
			return result, err
		}
		result.SkillSHA, err = skillArchiveDigest(resources.files)
		return result, err
	}
	if err != nil || result.Status != "RUNNING" {
		return result, err
	}
	client, err := s.runModel(ctx, owner, j.Request.Run)
	if err != nil {
		return result, err
	}
	if j.ResumeContext {
		if err = s.waitRepair(ctx, owner, j); err != nil {
			return result, err
		}
	}
	var imageFailure error
	for step := 0; ; step++ {
		tools, system, resources, err := s.projectPrompt(ctx, owner, j)
		if err != nil {
			return result, err
		}
		tools = append(tools, outputTool)
		remote, err := s.mcpCatalog(ctx, owner, j.Request.Session, resources, nil)
		if err != nil {
			return result, err
		}
		for _, n := range slices.Sorted(maps.Keys(remote)) {
			if slices.ContainsFunc(tools, func(t model.Tool) bool { return t.Name == n }) {
				return result, invalid("Tool name collision")
			}
			tools = append(tools, remote[n].tool)
		}
		repeats, err := s.failureStreak(ctx, owner, j.Request.Session)
		if err != nil {
			return result, err
		}
		if repeats >= 4 {
			cause := fail(409, "NO_PROGRESS", "NO_PROGRESS: repeated identical failed tool calls")
			if err := s.recordFailure(ctx, owner, j, turn, cause); err != nil {
				return result, err
			}
			return result, cause
		}
		finalRepairReply := j.RepairTarget != "" && step >= maxRepairTurns
		if finalRepairReply {
			tools = nil
			system += " The diagnostic turn limit has been reached. Summarize the repairs made and any remaining blocker in a final text reply."
		}
		readyToRetry := false
		if j.RepairTarget != "" {
			r, err := repairReceipt(ctx, s.db, owner, j)
			if err != nil {
				return result, err
			}
			if remaining := r.RepairBytesRemaining; remaining != nil {
				readyToRetry = *remaining == 0
				system += fmt.Sprintf(" The paused request still needs to free about %d input tokens.", (*remaining+2)/3)
			}
		}
		var messages []model.Message
		var recent []contextMessage
		var prepareErr error
		if !readyToRetry {
			messages, recent, prepareErr = s.preparedContext(ctx, owner, j, turn, system, tools, client)
			if status := client.Config.ImageFallback; status != 0 {
				messages = append(messages, imageFallbackNotice(status))
			}
			if repeats == 3 {
				messages = append(messages, model.Message{Role: "system", Content: "Three consecutive tool batches produced the same failure. Change your approach or explain the blocker."})
			}
		}
		if err = s.event(ctx, owner, j, turn, "turn_start", obj{}); err != nil {
			return result, err
		}
		if err = s.event(ctx, owner, j, turn, "message_start", obj{"role": "assistant"}); err != nil {
			return result, err
		}
		var streamErr error
		var reply model.Reply
		err = prepareErr
		if readyToRetry {
			reply.Message = model.Message{Role: "assistant", Content: "The edits covered the estimated input deficit. Retrying the original request."}
		} else if err == nil {
			turnClient := client
			deltas := deltaBatch{send: func(kind, text string) error {
				return s.event(ctx, owner, j, turn, kind, obj{"delta": text})
			}}
			turnClient.OnRetry = func(next int, issue *model.ResponseError) error {
				if err := deltas.flush(); err != nil {
					return err
				}
				payload := responseDetails(issue)
				payload["nextAttempt"] = next
				payload["maxAttempts"] = model.MaxResponseAttempts
				payload["resetOutput"] = true
				streamErr = s.event(ctx, owner, j, turn, "model_retry", payload)
				if streamErr == nil {
					streamErr = s.event(ctx, owner, j, turn, "message_start", obj{"role": "assistant"})
				}
				return streamErr
			}
			reply, err = turnClient.Complete(ctx, messages, tools, func(kind, delta string) {
				if streamErr == nil {
					streamErr = deltas.add(kind, delta)
					if streamErr != nil {
						cancel()
					}
				}
			})
			if streamErr == nil {
				streamErr = deltas.flush()
			}
		}
		if streamErr != nil && !errors.Is(streamErr, context.Canceled) {
			return result, streamErr
		}
		if ctx.Err() != nil {
			result.Status = "CANCELLED"
			return result, nil
		}
		if err != nil {
			if status := imageRejection(err, recent); client.Config.Images && status != 0 {
				if saved := s.recordFailure(ctx, owner, j, turn, err); saved != nil {
					return result, saved
				}
				next := store.Secret("turn_")
				if saved := s.runTx(ctx, owner, j, func(tx *sql.Tx) error {
					return retryInput(ctx, tx, owner, j, turn, next, recent)
				}); saved != nil {
					return result, saved
				}
				turn, imageFailure = next, err
				client.Config.Images = false
				client.Config.ImageFallback = status
				continue
			}
			if imageFailure != nil {
				err = imageFailure
			}
			if errors.Is(err, model.ErrContextLimit) {
				if err = s.beginRepair(ctx, owner, j, turn, err); err == nil {
					err = s.waitRepair(ctx, owner, j)
					if err == nil {
						continue
					}
				}
			}
			if saved := s.recordFailure(ctx, owner, j, turn, err); saved != nil {
				return result, saved
			}
			var issue *model.ResponseError
			if errors.As(err, &issue) {
				return result, fail(502, issue.Code, issue.Error())
			}
			return result, fail(502, "MODEL_ERROR", err.Error())
		}
		if finalRepairReply && len(reply.Message.Calls) > 0 {
			return result, fail(409, "CONTEXT_RECOVERY_FAILED", fmt.Sprintf("Recovery exceeded %d diagnostic turns", maxRepairTurns))
		}
		result.Answer, _ = reply.Message.Content.(string)
		local := []call{}
		serverCalls := []call{}
		ids := map[string]bool{}
		for _, raw := range reply.Message.Calls {
			if raw.ID == "" || ids[raw.ID] {
				return result, fail(502, "MODEL_ERROR", "Invalid tool call ID")
			}
			ids[raw.ID] = true
			if !slices.ContainsFunc(tools, func(t model.Tool) bool { return t.Name == raw.Function.Name }) {
				return result, fail(502, "MODEL_ERROR", "Model requested an unavailable tool")
			}
			item := call{ID: raw.ID, Turn: turn, Name: raw.Function.Name, Arguments: raw.ParsedArguments}
			switch {
			case slices.ContainsFunc(j.Request.Tools, func(t model.Tool) bool { return t.Name == item.Name }):
				local = append(local, item)
			default:
				serverCalls = append(serverCalls, item)
			}
		}
		details := obj{"toolCalls": append(slices.Clone(local), serverCalls...)}
		if len(local)+len(serverCalls) == 0 {
			images, err := s.replyImages(ctx, owner, j, &reply.Message)
			if err != nil {
				return result, err
			}
			result.Answer = messageText(reply.Message)
			if len(images) > 0 {
				mid := store.Secret("msg_")
				details["messageId"] = mid
				details["images"] = images
				result.Attachments = imageIDs(mid, images)
			}
		}
		if err := s.runTx(ctx, owner, j, func(tx *sql.Tx) error {
			if imageFailure != nil {
				if err := saveImageFallback(ctx, tx, owner, j, client.Config, recent); err != nil {
					return err
				}
			}
			var chat string
			e := tx.QueryRowContext(ctx, "DELETE FROM harness_context_recoveries WHERE owner=$1 AND run=$2 RETURNING chat", owner, j.Request.Run).Scan(&chat)
			if e == nil {
				if err := addEvent(ctx, tx, owner, j.Request.Session, j.Request.Run, turn, "context_recovery_end", obj{"recoverySessionId": chat}); err != nil {
					return err
				}
			} else if !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if err := record(ctx, tx, owner, j, turn, reply.Message, details); err != nil {
				return err
			}
			if reply.Usage != nil {
				if err := addEvent(ctx, tx, owner, j.Request.Session, j.Request.Run, turn, "context_usage", contextUsage(client.Config, reply.Usage)); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, "UPDATE harness_runs SET pending=$1 WHERE owner=$2 AND id=$3", jsonString(local), owner, j.Request.Run)
			return err
		}); err != nil {
			return result, err
		}
		imageFailure = nil
		for _, sc := range serverCalls {
			// Check the durable stop flag before each side effect, including remote MCP.
			var cancelled bool
			if err = s.db.QueryRowContext(ctx, "SELECT cancelled FROM harness_runs WHERE owner=$1 AND id=$2 AND worker_id=$3", owner, j.Request.Run, s.worker).Scan(&cancelled); err != nil {
				return result, err
			}
			if cancelled {
				result.Status = "CANCELLED"
				return result, nil
			}
			if err = s.event(ctx, owner, j, turn, "tool_execution_start", obj{"toolName": sc.Name, "toolCallId": sc.ID}); err != nil {
				return result, err
			}
			var value any
			var toolErr error
			if rt, ok := remote[sc.Name]; ok {
				var raw json.RawMessage
				raw, toolErr = s.callRemote(ctx, owner, j.Request.Session, rt, sc.Arguments)
				if toolErr == nil {
					value = string(raw)
				}
			} else {
				value, toolErr = s.serverTool(ctx, owner, j, sc)
			}
			status := "SUCCEEDED"
			if toolErr != nil {
				status = "FAILED"
				value = toolErr.Error()
			} else if j.Agent != "" && reviewableAction(sc) {
				result.executed = true
			}
			value, err = boundedOutput(ctx, s.db, owner, j, sc.Name, value)
			if err != nil {
				return result, err
			}
			err = s.runTx(ctx, owner, j, func(tx *sql.Tx) error {
				details := obj{"status": status, "toolName": sc.Name}
				if j.Agent != "" && toolErr == nil && (sc.Name == "skill" || sc.Name == "skills" && str(sc.Arguments, "action") == "read") {
					details["skillPath"], _ = normalized(str(sc.Arguments, "path"))
				}
				if err := record(ctx, tx, owner, j, turn, model.Message{Role: "tool", CallID: sc.ID, Content: textOf(value)}, details); err != nil {
					return err
				}
				return addEvent(ctx, tx, owner, j.Request.Session, j.Request.Run, turn, "tool_execution_end", obj{"toolCallId": sc.ID, "toolName": sc.Name, "status": status, "result": value})
			})
			if err != nil {
				return result, err
			}
		}
		if err = s.event(ctx, owner, j, turn, "turn_end", obj{}); err != nil {
			return result, err
		}
		if len(local) > 0 {
			result.Status = "REQUIRES_ACTION"
			result.Tools = local
			result.SkillSHA, err = skillArchiveDigest(resources.files)
			if err != nil {
				return result, err
			}
			err = s.event(ctx, owner, j, turn, "agent_requires_action", obj{"toolCalls": local})
			return result, err
		}
		if len(serverCalls) == 0 {
			queued := false
			err := s.runTx(ctx, owner, j, func(tx *sql.Tx) error {
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_inputs WHERE owner=$1 AND run=$2 AND NOT applied)", owner, j.Request.Run).Scan(&queued); err != nil {
					return err
				}
				if !queued {
					_, err := tx.ExecContext(ctx, "INSERT INTO harness_closed_inputs(owner,run) VALUES($1,$2) ON CONFLICT DO NOTHING", owner, j.Request.Run)
					return err
				}
				return nil
			})
			if err != nil {
				return result, err
			}
			if !queued {
				result.Status = "COMPLETED"
				return result, nil
			}
		}
		turn = store.Secret("turn_")
		if err = s.runTx(ctx, owner, j, func(tx *sql.Tx) error { return s.applyInputs(ctx, tx, owner, j, turn) }); err != nil {
			return result, err
		}
	}
}
func recordInput(ctx context.Context, tx *sql.Tx, owner string, j job, turn string, in input) error {
	msg := contextMessage{Files: in.Files, Message: model.Message{Role: in.Role, Content: textOf(in.Content), CallID: in.CallID}}
	details := obj{}
	if len(in.Images) > 0 {
		if err := validateImages(in.Images); err != nil {
			return err
		}
		details["images"] = in.Images
		details["content"] = in.Content
	}
	if in.Status != "" {
		details["status"] = in.Status
	}
	if in.toolName != "" {
		details["toolName"] = in.toolName
	}
	if in.Role == "user" && j.RepairTarget == "" {
		// Internal wakeups also use the user role. Only questions and steering
		// inputs get a lookup, never tool results or background notifications.
		var reference []string
		if j.Agent != "" {
			event, err := agentReference(ctx, tx, owner, j)
			if err != nil {
				return err
			}
			reference = append(reference, event)
		}
		if in.source == "" || in.source == "USER" || in.source == "FEISHU" {
			question := strings.TrimPrefix(messageText(msg.Message), "[FEISHU] ")
			passages, err := wikiPassages(ctx, tx, owner, question)
			if err != nil {
				return err
			}
			if passages != "" {
				reference = append(reference, passages)
			}
		}
		msg.Reference = strings.Join(reference, "\n")
	}
	return recordMessage(ctx, tx, owner, j, turn, msg, details)
}
func (s *Server) applyInputs(ctx context.Context, tx *sql.Tx, owner string, j job, turn string) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,body FROM harness_inputs WHERE owner=$1 AND run=$2 AND NOT applied ORDER BY created_at,id", owner, j.Request.Run)
	if err != nil {
		return err
	}
	type queued struct {
		id    string
		value input
	}
	var inputs []queued
	for rows.Next() {
		var q queued
		var raw string
		if err = rows.Scan(&q.id, &raw); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(raw), &q.value); err != nil {
			break
		}
		inputs = append(inputs, q)
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	ids := []string{}
	for _, q := range inputs {
		if err := recordInput(ctx, tx, owner, j, turn, q.value); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE harness_inputs SET applied=true WHERE owner=$1 AND run=$2 AND id=$3", owner, j.Request.Run, q.id); err != nil {
			return err
		}
		ids = append(ids, q.id)
	}
	if len(ids) > 0 {
		return addEvent(ctx, tx, owner, j.Request.Session, j.Request.Run, turn, "run_input_batch_applied", obj{"inputIds": ids})
	}
	return nil
}
func unknownTool(name string) error { return fmt.Errorf("unknown tool %q", name) }
