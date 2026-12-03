package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
)

func taskRequirements(t obj) string {
	deps := stringsFrom(t["dependsOn"])
	slices.Sort(deps)
	return jsonString([]any{str(t, "title"), str(t, "description"), str(t, "acceptance"), str(t, "parentId"), deps})
}
func terminalTask(t obj) bool { return t["status"] == "DONE" || t["status"] == "CANCELLED" }
func validateTask(ctx context.Context, db *sql.Tx, owner, agent, id string, task, old obj, all map[string]obj) error {
	deps := stringsFrom(task["dependsOn"])
	if len(deps) > 100 || len([]rune(str(task, "description"))) > 8000 || len([]rune(str(task, "acceptance"))) > 4000 {
		return invalid("Task plan exceeds its size limit")
	}
	for i, d := range deps {
		if all[d] == nil || slices.Contains(deps[:i], d) {
			return invalid("Unknown or duplicate task dependency")
		}
	}
	if parent := str(task, "parentId"); parent != "" {
		p := all[parent]
		if p == nil || p["conversationId"] != task["conversationId"] || terminalTask(p) && !terminalTask(task) {
			return invalid("Choose an open parent in the same conversation")
		}
	}
	if old != nil && taskRequirements(old) != taskRequirements(task) {
		if task["status"] == "DONE" {
			return invalid("Verify changed requirements before marking DONE")
		}
		task["evidence"] = []any{}
	}
	all[id] = task
	edges := map[string][]string{}
	for k, node := range all {
		edges[k] = append(edges[k], stringsFrom(node["dependsOn"])...)
		if parent := str(node, "parentId"); parent != "" {
			edges[parent] = append(edges[parent], k)
		}
		if !terminalTask(task) && node["status"] == "DONE" && slices.Contains(stringsFrom(node["dependsOn"]), id) {
			return invalid("Reopen dependent tasks first")
		}
	}
	state := map[string]int{}
	var visit func(string) bool
	visit = func(k string) bool {
		if state[k] != 0 {
			return state[k] == 2
		}
		state[k] = 1
		for _, n := range edges[k] {
			if !visit(n) {
				return false
			}
		}
		state[k] = 2
		return true
	}
	for k := range all {
		if !visit(k) {
			return invalid("Task dependency or parent cycle")
		}
	}
	evidence, _ := task["evidence"].([]any)
	if len(evidence) > 20 {
		return invalid("Too many evidence references")
	}
	latest := str(task, "lastRunId")
	citedLatest := latest == ""
	for _, raw := range evidence {
		e, ok := raw.(map[string]any)
		if !ok || strings.TrimSpace(str(e, "note")) == "" || len([]rune(str(e, "note"))) > 2000 {
			return invalid("Evidence needs a brief note")
		}
		var role, run, sourceAgent string
		err := db.QueryRowContext(ctx, `SELECT x.role,m.run,p.agent FROM harness_messages m JOIN harness_message_meta x ON x.owner=m.owner AND x.id=m.id JOIN harness_sessions s ON s.owner=m.owner AND s.id=m.session JOIN harness_projects p ON p.owner=s.owner AND p.id=s.project WHERE m.owner=$1 AND m.session=$2 AND m.id=$3`, owner, str(e, "sessionId"), str(e, "messageId")).Scan(&role, &run, &sourceAgent)
		if err != nil || role != "tool" && role != "assistant" || sourceAgent != agent && str(e, "sessionId") != str(task, "delegateSessionId") {
			return invalid("Evidence must reference output from an owned Project or delegation")
		}
		if latest == run {
			citedLatest = true
		}
	}
	if task["status"] != "DONE" {
		return nil
	}
	for _, d := range deps {
		if all[d]["status"] != "DONE" {
			return invalid("Finish dependencies before completion")
		}
	}
	for _, node := range all {
		if str(node, "parentId") == id && !terminalTask(node) {
			return invalid("Finish or cancel child tasks before completion")
		}
	}
	if str(task, "acceptance") != "" && len(evidence) == 0 || !citedLatest {
		return invalid("Provide evidence from the latest verification")
	}
	var busy bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_delegations WHERE owner=$1 AND task=$2)", owner, id).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return invalid("Wait for active work before completion")
	}
	if latest != "" && str(task, "lastRequirements") != "" && str(task, "lastRequirements") != taskRequirements(task) {
		return invalid("Run verification against the updated requirements")
	}
	return nil
}
func linkTask(ctx context.Context, tx *sql.Tx, owner, agent, id, run, session string, peer bool) error {
	if id == "" {
		return nil
	}
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT body FROM harness_tasks WHERE owner=$1 AND agent=$2 AND id=$3", owner, agent, id).Scan(&raw); err != nil {
		return err
	}
	var t obj
	if err := json.Unmarshal([]byte(raw), &t); err != nil {
		return err
	}
	if terminalTask(t) || str(t, "acceptance") == "" {
		return invalid("Dispatch an open task with acceptance criteria")
	}
	for _, d := range stringsFrom(t["dependsOn"]) {
		var data string
		var dep obj
		if err := tx.QueryRowContext(ctx, "SELECT body FROM harness_tasks WHERE owner=$1 AND agent=$2 AND id=$3", owner, agent, d).Scan(&data); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(data), &dep); err != nil {
			return err
		}
		if dep["status"] != "DONE" {
			return invalid("Task is waiting for dependencies")
		}
	}
	if peer {
		t["delegateSessionId"] = session
		t["delegateRunId"] = run
	} else {
		t["lastRunId"] = run
		t["sessionId"] = session
		t["lastRequirements"] = taskRequirements(t)
	}
	rev := asInt(t["revision"])
	t["revision"] = rev + 1
	t["status"] = "DOING"
	res, err := tx.ExecContext(ctx, "UPDATE harness_tasks SET body=$1,revision=$2 WHERE owner=$3 AND id=$4 AND revision=$5", jsonString(t), rev+1, owner, id, rev)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if n == 0 {
		return fail(409, "REVISION_CONFLICT", "Reload the task")
	}
	return err
}
