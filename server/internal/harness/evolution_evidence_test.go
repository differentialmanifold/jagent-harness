package harness

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
)

func TestEvolutionEvidence(t *testing.T) {
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "false")
	db, _ := replicaDB(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	inbox := func(owner, run, source, status, question, answer string, created int) {
		t.Helper()
		body := jsonString(obj{"text": question, "files": []string{"secret-file"}, "replyTo": "secret-recipient"})
		exec(`INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run)
		 VALUES($1,$2,'agent_primary','secret-chat',$3,$4,$5,$6,'',$7,$2)`, owner, run, source, body, status, answer, created)
	}
	ready := func(want bool) {
		t.Helper()
		got, err := hasEvolutionWork(ctx, db, false)
		if err != nil || got != want {
			t.Fatalf("ready %v, want %v: %v", got, want, err)
		}
	}
	observe := func(limit int) []evolutionObservation {
		t.Helper()
		items, err := evolutionObservations(ctx, db, limit, false)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	for _, source := range []string{"EVOLUTION", "KNOWLEDGE_REVIEW", "WIKI_DREAM", "CHECK", "AGENT"} {
		inbox("local", source, source, "DONE", "secret-internal", "secret-internal", 1)
	}
	inbox("local", "running", "USER", "RUNNING", "secret-busy", "", 1)
	inbox("local", "cancel", "USER", "FAILED", "secret-cancelled", "", 2)
	exec(`INSERT INTO harness_runs VALUES('local','cancel','secret-chat','','CANCELLED',true,'{}','','[]',2,'')`)
	ready(false)
	inbox("local", "secret-run", "USER", "DONE", "Export CSV. Authorization: Bearer secret-key", "Working", 10)
	inbox("local", "reply", "PROJECT", "PENDING", "secret-callback", "PDF created. token=secret-password", 20)
	exec(`INSERT INTO harness_runs VALUES('local','job','project','','RUNNING',false,'{}','{"answer":"Project created PDF"}','[]',11,'')`)
	for _, member := range []string{"job", "reply", "task", "assistant"} {
		exec(`INSERT INTO harness_work_links VALUES('local','secret-chat',$1,'secret-run')`, member)
	}
	inbox("local", "assistant", "AGENT", "DONE", "secret-agent", "Planning", 13)
	exec(`INSERT INTO harness_tasks VALUES('local','task','a','secret-chat',1,1,'{}')`)
	ready(false)
	exec(`UPDATE harness_runs SET phase='COMPLETED' WHERE id='job'`)
	ready(false)
	exec(`UPDATE harness_inbox SET status='DONE' WHERE id='reply'`)
	ready(false)
	exec(`UPDATE harness_tasks SET due=0`)
	ready(true)
	event := func(seq int, kind string, payload obj) {
		t.Helper()
		exec(`INSERT INTO harness_events VALUES('local','project',$1,'job',$2)`, seq,
			jsonString(streamEvent{Created: stamp(1000 + int64(seq)), Type: kind, Payload: payload}))
	}
	event(1, "message_end", obj{"message": obj{"content": "model returned HTTP 422", "metadata": obj{"kind": "model_failure", "error": "secret-internal"}}})
	event(2, "model_retry", obj{"code": "INVALID_TOOL_JSON", "error": "secret-error"})
	event(3, "tool_execution_end", obj{"status": "SUCCEEDED", "toolName": "read", "result": "secret-results"})
	event(4, "tool_execution_end", obj{"status": "FAILED", "toolName": "secret-custom-tool", "result": "secret-results"})
	event(5, "agent_end", obj{"message": "secret-project"})
	// The same session and run ID may exist in a second account.
	inbox("secret-owner", "secret-run", "USER", "FAILED", "Unrelated account", "", 7)
	exec(`UPDATE harness_inbox SET error='Harness stopped during this decision' WHERE owner='secret-owner'`)
	items := observe(8)
	if len(items) != 1 || items[0].Owner != "secret-owner" {
		t.Fatalf("expected the oldest request first and no mixed accounts: %v", items)
	}
	exec(`INSERT INTO harness_evolution_seen VALUES('secret-owner','secret-run')`)
	local := observe(8)
	if len(local) != 1 || local[0].Owner != "local" {
		t.Fatal(local)
	}
	other, task := items[0], local[0]
	if other.Ref == task.Ref || other.Answer != "" || other.ToolCalls != 0 || other.Status != "FAILED" || !slices.Contains(other.Signals, "Harness stopped") {
		t.Fatalf("missing pre-run failure or merged accounts: %+v", other)
	}
	if !strings.Contains(task.Answer, "PDF created") || task.Status != "DONE" || task.ToolCalls != 2 || task.ToolFailures != 1 || task.Retries != 1 || task.Projects["COMPLETED"] != 1 || task.Agents["DONE"] != 1 || task.DurationMS != 995 || !slices.Contains(task.Signals, "model returned HTTP 422") {
		t.Fatalf("lost linked outcomes: %+v", task)
	}
	exec(`INSERT INTO harness_evolution_seen VALUES('local','secret-run')`)
	ready(false)
	if got, err := evolutionStoredObservation(ctx, db, "local", "secret-run"); err != nil || got.Ref != task.Ref || got.Answer != task.Answer {
		t.Fatalf("cannot reopen the cited task: %+v, %v", got, err)
	}
	if _, err := evolutionStoredObservation(ctx, db, "local", "missing"); err != sql.ErrNoRows {
		t.Fatalf("expected deleted task to be skipped, got %v", err)
	}
	inbox("local", "correction", "USER", "DONE", "I wanted CSV", "", 21)
	detail, err := evolutionDetails(ctx, db, task)
	if err != nil {
		t.Fatal(err)
	}
	raw := jsonString(detail)
	if !strings.Contains(raw, "Project created PDF") || !strings.Contains(raw, "I wanted CSV") || !strings.Contains(raw, `"read":1`) || strings.Contains(raw, "Unrelated account") || strings.Contains(raw+jsonString(items)+jsonString(local), "secret-") {
		t.Fatalf("unexpected details %s, items %s", raw, jsonString(items))
	}
	if got := observe(8); len(got) != 1 || got[0].Status != "UNANSWERED" {
		t.Fatal(got)
	}
	prior, err := evolutionPrior(ctx, db, observe(8)[0])
	if err != nil || len(prior) != 1 || !strings.Contains(jsonString(prior), "PDF created") || strings.Contains(jsonString(prior), "secret-") {
		t.Fatalf("missing or unsafe context for a correction: %v %v", prior, err)
	}
	inbox("local", "older", "USER", "FAILED", "Older", "", 22)
	inbox("local", "newer", "FEISHU", "FAILED", "Newer", "", 23)
	if got := observe(1); len(got) != 1 || got[0].Root != "correction" {
		t.Fatal(got)
	}
	if got := observe(2); len(got) != 2 || got[0].Root != "correction" || got[1].Root != "older" {
		t.Fatal(got)
	}
}

func TestEvolutionPreviousRunDiagnosis(t *testing.T) {
	db, _ := replicaDB(t)
	ctx := t.Context()
	add := func(id, state, question, problem string, created int) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run)
		 VALUES('member',$1,'agent_primary','chat','USER',$2,$3,CASE WHEN $3='DONE' THEN 'Both errors confirmed.' ELSE '' END,$4,$5,$1)`, id, jsonString(obj{"text": question}), state, problem, created)
		if err != nil {
			t.Fatal(err)
		}
	}
	add("a", "FAILED", "Export file", "Context still cannot fit after JAgent recovery: context compaction failed: model returned an empty compaction summary", 1)
	add("b", "FAILED", "Continue", "INTERRUPTED: unexpected EOF", 2)
	add("c", "DONE", "Check the two errors from the last run", "", 3)
	failures, err := evolutionObservations(ctx, db, 8, true)
	if err != nil || len(failures) != 2 || !slices.Contains(failures[0].Signals, "empty compaction summary") || !slices.Contains(failures[1].Signals, "stream interrupted") {
		t.Fatalf("missing incident: %+v %v", failures, err)
	}
	if _, err := db.Exec("INSERT INTO harness_evolution_seen VALUES('member','a'),('member','b')"); err != nil {
		t.Fatal(err)
	}
	if ready, err := hasEvolutionWork(ctx, db, true); ready || err != nil {
		t.Fatalf("passive mode selected ordinary success: %v, %v", ready, err)
	}
	for i, e := range []streamEvent{
		{Type: "model_retry", Payload: obj{"code": "MODEL_RESPONSE_INTERRUPTED"}},
		{Type: "compaction_end", Payload: obj{"code": "COMPACTION_EMPTY_FALLBACK", "summary": "private"}},
	} {
		if _, err := db.Exec("INSERT INTO harness_events VALUES('member','chat',$1,'c',$2)", i+1, jsonString(e)); err != nil {
			t.Fatal(err)
		}
	}
	tasks, err := evolutionObservations(ctx, db, 8, false)
	if err != nil || len(tasks) != 1 || tasks[0].Status != "DONE" || tasks[0].Retries != 1 || !slices.Contains(tasks[0].Signals, "empty compaction summary (used fallback)") || strings.Contains(jsonString(tasks), "private") {
		t.Fatalf("lost recovered signals: %+v %v", tasks, err)
	}
	prior, err := evolutionPrior(ctx, db, tasks[0])
	if err != nil || len(prior) != 2 || prior[0]["failure"] != "empty compaction summary" || prior[1]["failure"] != "stream interrupted" {
		t.Fatalf("lost earlier failures: %v %v", prior, err)
	}
}

func TestPassiveEvolutionSeesFailedDelegatedWork(t *testing.T) {
	db, _ := replicaDB(t)
	ctx := t.Context()
	if _, err := db.Exec(`INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run)
	 VALUES('member','root','agent_primary','chat','USER','{}','DONE','Project stopped','',1,'root'),
	       ('member','ordinary','agent_primary','chat','USER','{}','DONE','Hello','',2,'ordinary');
	 INSERT INTO harness_runs VALUES('member','job','project','','INTERRUPTED',false,'{}','','[]',1,'');
	 INSERT INTO harness_work_links VALUES('member','chat','job','root')`); err != nil {
		t.Fatal(err)
	}
	items, err := evolutionObservations(ctx, db, 8, true)
	if err != nil || len(items) != 1 || items[0].Root != "root" || items[0].Projects["INTERRUPTED"] != 1 {
		t.Fatalf("failed delegated Project missing: %+v %v", items, err)
	}
}
