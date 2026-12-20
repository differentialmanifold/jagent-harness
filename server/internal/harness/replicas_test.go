package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/lib/pq"
)

// With JAGENT_TEST_POSTGRES_URL each replica uses a separate pool in an
// isolated test schema. The default fixture shares a serialized SQLite handle.
func TestReplicas(t *testing.T) {
	ctx := t.Context()
	t.Setenv("JAGENT_PERSONAL_LEARNING_ENABLED", "false")
	t.Setenv("JAGENT_APPLICATION_ID", store.Secret("replica-test-"))
	address := os.Getenv("JAGENT_TEST_POSTGRES_URL")
	postgres := address != ""
	if !postgres {
		address = "sqlite::memory:"
	}
	open := func() *sql.DB {
		db, err := store.Open(ctx, address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open()
	if postgres {
		var schema string
		if err := db.QueryRow("SELECT current_schema()").Scan(&schema); err != nil || !strings.HasPrefix(schema, "jagent_") {
			t.Fatal("expected isolated schema", schema, err)
		}
		t.Cleanup(func() {
			if _, err := db.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE"); err != nil {
				t.Error(err)
			}
		})
	}
	const token = "replica-test"
	if _, err := db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','Local',true,$1,0)", store.Hash(token)); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 8)
	aborted := make(chan struct{}, 8)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req obj
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		started <- struct{}{}
		<-r.Context().Done()
		aborted <- struct{}{}
	}))
	t.Cleanup(provider.Close)
	client := model.Client{Config: model.Config{BaseURL: provider.URL, Model: "fixture", Attempts: 1, Window: 128000}, HTTP: provider.Client()}
	launch := func() (*authFixture, func()) {
		pool := db
		if postgres {
			pool = open()
		}
		lifetime, cancel := context.WithCancel(ctx)
		s, err := New(lifetime, pool, client, Source{})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		s.SetAdminToken("test-operator")
		server := httptest.NewServer(s)
		stop := sync.OnceFunc(func() { cancel(); server.Close(); s.Wait() })
		t.Cleanup(stop)
		return &authFixture{s: s, server: server, db: pool, token: token}, stop
	}
	wait := func(ch chan struct{}) {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for model")
		}
	}
	a, stopA := launch()
	if err := a.s.ensurePrimaryAgent(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	var chat string
	if err := db.QueryRow("SELECT id FROM harness_conversations WHERE owner='local'").Scan(&chat); err != nil {
		t.Fatal(err)
	}
	path := "personal/agents/agent_primary/conversations/" + chat
	if code, data := a.bearer(t, "POST", path, `{"messageId":"first","text":"hello"}`); code != 200 {
		t.Fatal(code, string(data))
	}
	wait(started)
	b, _ := launch()
	if code, body := b.call(t, "GET", "admin/status", map[string]string{"Authorization": "Admin test-operator"}, ""); code != 200 || !strings.Contains(string(body), `"instanceId":"`+b.s.worker+`"`) {
		t.Fatal(code, string(body))
	}
	for i := 0; i < 10; i++ {
		if err := a.s.acquirePassword(ctx, "127.0.0.1:42", "guest"); err != nil {
			t.Fatal(err)
		}
		a.s.passwords.release()
	}
	if err := b.s.acquirePassword(ctx, "127.0.0.1:43", "guest"); err == nil || problemFor(err).Code != "LOGIN_BUSY" {
		t.Fatal("rate limit", err)
	}
	if a.s.worker == "" || b.s.worker == "" || a.s.worker == b.s.worker {
		t.Fatal("replicas need distinct generated IDs")
	}
	if !a.s.feishu.leader.Load() || b.s.feishu.leader.Load() {
		t.Fatal("expected one elected Feishu worker")
	}
	feishuPath := "personal/agents/agent_primary/feishu"
	if code, body := b.bearer(t, "GET", feishuPath, ""); code != 200 || !strings.Contains(string(body), "DISCONNECTED") {
		t.Fatalf("forwarded Feishu status: %d %s", code, body)
	}
	if code, body := b.bearer(t, "POST", feishuPath+"/reconnect", "{}"); code != 400 || !strings.Contains(string(body), "Connect a Feishu app first") {
		t.Fatalf("forwarded Feishu error: %d %s", code, body)
	}
	r, err := getReceipt(ctx, db, "local", "first")
	if err != nil || r.Status != "RUNNING" {
		t.Fatal("new replica interrupted live work", r, err)
	}
	if code, data := b.bearer(t, "POST", "runs/"+r.Run+"/stop", ""); code != 200 {
		t.Fatal(code, string(data))
	}
	wait(aborted)
	// A device can poll one instance while the user talks to another.
	const device = "desk"
	secret := strings.Repeat("x", 64)
	auth := map[string]string{"Authorization": "Device " + secret}
	if _, err := db.Exec(`INSERT INTO harness_devices(owner,id,secret_hash,descriptor,last_seen,hidden) VALUES ('local','desk',$1,'{"deviceId":"desk","workspaces":true}',$2,false)`, store.Hash(secret), now()); err != nil {
		t.Fatal(err)
	}
	poll := make(chan []byte, 1)
	go func() { _, data := b.call(t, "GET", "device/poll", auth, ""); poll <- data }()
	// Wait for the long poll to park before creating the lookup.
	deadline := time.Now().Add(3 * time.Second)
	for {
		b.s.mu.Lock()
		ch := b.s.waiting[key("local", "device", device)]
		b.s.mu.Unlock()
		if ch != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no device poll")
		}
		time.Sleep(time.Millisecond)
	}
	answer := make(chan []byte, 1)
	go func() { _, data := a.bearer(t, "GET", "devices/desk/workspaces?path=demo", ""); answer <- data }()
	var result struct {
		WorkspaceRequest struct{ RequestID, Path string }
	}
	if err := json.Unmarshal(<-poll, &result); err != nil || result.WorkspaceRequest.Path != "demo" {
		t.Fatal(result, err)
	}
	reply := func(id string, accepted bool) {
		code, data := b.call(t, "POST", "device/requests/result", auth, jsonString(obj{"requestId": id, "directories": []string{"example"}}))
		var ack struct{ Accepted bool }
		if code != 200 || json.Unmarshal(data, &ack) != nil || ack.Accepted != accepted {
			t.Fatal(code, string(data))
		}
	}
	reply("stale", false)
	reply(result.WorkspaceRequest.RequestID, true)
	if data := <-answer; !strings.Contains(string(data), "example") {
		t.Fatal(string(data))
	}
	reply(result.WorkspaceRequest.RequestID, false)

	// Only one exchange may advance a claimed job, even on separate replicas.
	ss, err := a.s.newProjectSession(ctx, "local", "", sessionOptions{DeviceID: device, WorkspacePath: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := a.s.enqueueRun(ctx, "local", submission{Session: ss.ID, Run: "queued", Messages: []input{{Role: "user", Content: "stop before claim"}}}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.s.stopRun(ctx, "local", queued.Request.Run); err != nil {
		t.Fatal(err)
	}
	if job, err := getJob(ctx, a.db, "local", "queued"); err != nil || job.Status != "CANCELLED" || job.Response == nil {
		t.Fatal(job, err)
	}

	j, err := a.s.enqueueRun(ctx, "local", submission{Session: ss.ID, Run: "exchange", Messages: []input{{Role: "user", Content: "hello"}}}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if code, data := b.call(t, "GET", "device/poll", auth, ""); code != 200 || !strings.Contains(string(data), "exchange") {
		t.Fatal(code, string(data))
	}
	// The Harness stores only the device locator. A second replica can
	// retrieve an excerpt without access to the originating filesystem.
	digest := strings.Repeat("a", 64)
	if err := store.Transaction(ctx, a.db, func(tx *sql.Tx) error {
		return registerOutputs(ctx, tx, "local", j, []string{digest})
	}); err != nil {
		t.Fatal(err)
	}
	var local bool
	if err := b.db.QueryRowContext(ctx, "SELECT content IS NULL AND device_id='desk' FROM harness_outputs WHERE owner='local' AND session=$1 AND id=$2", ss.ID, digest).Scan(&local); err != nil || !local {
		t.Fatal("expected device-only output", err)
	}
	page := make(chan error, 1)
	go func() {
		value, err := b.s.readOutput(ctx, "local", j, obj{"outputId": digest, "query": "marker"})
		if err == nil && str(value.(obj), "content") != "marker" {
			t.Errorf("unexpected page %v", value)
		}
		page <- err
	}()
	var req struct {
		OutputRequest struct{ RequestID, OutputID, Query string }
	}
	if code, data := a.call(t, "GET", "device/poll?availableSlots=0", auth, ""); code != 200 || json.Unmarshal(data, &req) != nil || req.OutputRequest.OutputID != digest || req.OutputRequest.Query != "marker" {
		t.Fatal(code, string(data))
	}
	resultPage := obj{"requestId": req.OutputRequest.RequestID, "sessionId": ss.ID, "outputId": digest, "content": "marker", "bytes": 6, "offset": 0, "nextOffset": 6, "matchOffset": 0}
	if code, data := a.call(t, "POST", "device/requests/result", auth, jsonString(resultPage)); code != 200 || !strings.Contains(string(data), "true") {
		t.Fatal(code, string(data))
	}
	if err := <-page; err != nil {
		t.Fatal(err)
	}
	j.Status = "CLAIMED"
	done := make(chan error, 1)
	go func() { _, err := a.s.advance("local", j, j.Request.Messages); done <- err }()
	wait(started)
	if _, err = b.s.advance("local", j, j.Request.Messages); err == nil || problemFor(err).Code != "RUN_ACTIVE" {
		t.Fatal("duplicate exchange", err)
	}
	if err = b.s.stopRun(ctx, "local", "exchange"); err != nil {
		t.Fatal(err)
	}
	wait(aborted)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	// Submit through one API, then observe and cancel by ID on either replica.
	direct, err := b.s.newProjectSession(ctx, "local", "", sessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + token, "Prefer": "respond-async"}
	body := jsonString(obj{"sessionId": direct.ID, "runId": "direct", "messages": []input{{Role: "user", Content: "hello"}}})
	if code, data := b.call(t, "POST", "chat", headers, body); code != 202 || !strings.Contains(string(data), "direct") {
		t.Fatal(code, string(data))
	}
	wait(started)
	if code, data := a.bearer(t, "POST", "runs/direct/stop", ""); code != 200 {
		t.Fatal(code, string(data))
	}
	wait(aborted)
	// Two survivors race to take over while the expired worker is still running.
	c, _ := launch()
	if c.s.worker == a.s.worker || c.s.feishu.leader.Load() {
		t.Fatal("new instance reused identity or took live assignment")
	}
	stale := job{Request: submission{Run: "abandoned", Session: "other"}}
	if _, err = db.Exec(`INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at,worker_id)
 VALUES('local','abandoned','other','','RUNNING',false,$1,'','[]',0,$2)`, jsonString(stale), a.s.worker); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE harness_instances SET heartbeat=0 WHERE id=$1", a.s.worker); err != nil {
		t.Fatal(err)
	}
	if err := a.s.heartbeat(ctx); err != errExpired {
		t.Fatal("renewed expired instance", err)
	}
	if err := a.s.finish(ctx, "local", stale, initial(stale, "COMPLETED")); err != errExpired {
		t.Fatal("accepted expired completion before recovery", err)
	}
	recovered := make(chan error, 2)
	for _, replica := range []*Server{b.s, c.s} {
		go func() { recovered <- replica.reconcile(ctx) }()
	}
	for range 2 {
		if err := <-recovered; err != nil {
			t.Fatal(err)
		}
	}
	if err := a.s.feishu.checkLeader(ctx); err == nil || b.s.feishu.leader.Load() == c.s.feishu.leader.Load() {
		t.Fatal("expected exactly one surviving Feishu owner")
	}
	if err := a.s.finish(ctx, "local", stale, initial(stale, "COMPLETED")); err != errExpired {
		t.Fatal("accepted late completion", err)
	}
	stopA()
	if events, _, err := b.s.events(ctx, "local", "other", "abandoned", 0); err != nil || len(events) != 1 || events[0].Type != "agent_error" {
		t.Fatal("expected one interruption", events, err)
	}
	lost, err := getJob(ctx, db, "local", "abandoned")
	if err != nil || lost.Status != "INTERRUPTED" {
		t.Fatal(lost, err)
	}
}

func TestRecoverAbandonedWork(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, worker: "survivor"}
	if _, err := db.Exec(`INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at,worker_id)
 VALUES('local','exchange','desk','device','CLAIMED',false,'{}','','["tool"]',0,'dead')`); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"USER", reviewSource, dreamSource, repairSource} {
		r := receipt{ID: source, Source: source, Session: source, Agent: primaryAgentID, Run: "run_" + source}
		if err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
			return enqueue(ctx, tx, "local", r)
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("UPDATE harness_inbox SET status='RUNNING',worker_id='dead'"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.recoverRuns(ctx); err != nil {
			t.Fatal(err)
		}
		if err := s.recoverDecisions(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var held bool
	if err := db.QueryRow(`SELECT phase='CLAIMED' AND worker_id='' AND device_id='device' AND pending='["tool"]'
 FROM harness_runs WHERE id='exchange'`).Scan(&held); err != nil || !held {
		t.Fatal("device claim or pending tools changed", err)
	}
	for _, source := range []string{reviewSource, dreamSource, repairSource} {
		r, err := getReceipt(ctx, db, "local", source)
		if err != nil || r.Status != "PENDING" || (r.Run != "run_"+source) != (source == repairSource) {
			t.Fatalf("unexpected retry for %s: %+v, %v", source, r, err)
		}
	}
	if r, err := getReceipt(ctx, db, "local", "USER"); err != nil || r.Status != "FAILED" {
		t.Fatal(r, err)
	}
	if r, err := getReceipt(ctx, db, "local", "recovery_run_USER"); err != nil || r.Source != "RECOVERY" || r.Status != "PENDING" {
		t.Fatal(r, err)
	}
}

func TestRestartReleasesDelegationsAndNotifiesRequester(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db, worker: "replacement"}
	for _, tc := range []struct{ run, agent, source string }{
		{"project", "", "PROJECT"}, {"peer", "assistant", "AGENT_REPLY"},
	} {
		j := job{Agent: tc.agent, Request: submission{Run: tc.run, Session: "work-" + tc.run}}
		if _, err := db.ExecContext(ctx, `INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at,worker_id)
			VALUES('local',$1,$2,'','RUNNING',false,$3,'','[]',0,$4)`, tc.run, j.Request.Session, jsonString(j), "dead"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO harness_delegations(owner,run,agent,conversation,task,read_only)
			VALUES('local',$1,'requester','origin','task',false)`, tc.run); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := s.recoverRuns(ctx); err != nil {
				t.Fatal(err)
			}
		}
		r, err := getReceipt(ctx, db, "local", "result_"+tc.run)
		if err != nil || r.Session != "origin" || r.Agent != "requester" || r.Source != tc.source || r.Task != "task" || !strings.Contains(r.Text, "INTERRUPTED") {
			t.Fatalf("missing interruption callback for %s: %+v, %v", tc.run, r, err)
		}
		events, _, err := s.events(ctx, "local", j.Request.Session, tc.run, 0)
		if err != nil || len(events) != 1 || events[0].Type != "agent_error" {
			t.Fatalf("unexpected terminal events: %+v, %v", events, err)
		}
	}
	var reservations, callbacks int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*),(SELECT COUNT(*) FROM harness_inbox) FROM harness_delegations").Scan(&reservations, &callbacks); err != nil || reservations != 0 || callbacks != 2 {
		t.Fatalf("reservations %d, callbacks %d: %v", reservations, callbacks, err)
	}
}

func TestDueTasksBatch(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Server{db: db}
	for i := 1; i <= 40; i++ {
		if _, err := db.ExecContext(ctx, `INSERT INTO harness_tasks(owner,id,agent,conversation,revision,due,body)
		VALUES('local',$1,'agent','chat',1,$2,'{"ownerId":"agent","conversationId":"chat","revision":1}')`, store.Secret("task_"), i); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []int{32, 40, 40} {
		if err := s.dueTasks(ctx); err != nil {
			t.Fatal(err)
		}
		var receipts, last int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*),(SELECT count(*) FROM harness_tasks WHERE due=0) FROM harness_inbox WHERE status='PENDING' AND source='CHECK'`).Scan(&receipts, &last); err != nil || receipts != want || last != want {
			t.Fatalf("got %d receipts and %d tasks, want %d: %v", receipts, last, want, err)
		}
	}
}
