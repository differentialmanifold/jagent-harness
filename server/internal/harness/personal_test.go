package harness

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

func TestPersonalChatRunnerBinding(t *testing.T) {
	ctx := t.Context()
	requests := make(chan []model.Message, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/open-apis/") {
			// The simulated Feishu connection also sends a typing reaction.
			io.WriteString(w, `{"code":0,"tenant_access_token":"test-token","expire":7200,"data":{}}`)
			return
		}
		var q struct{ Messages []model.Message }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		requests <- q.Messages
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Content: "OK"}}}})
	}))
	t.Cleanup(provider.Close)
	f := newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "fixture", Window: 128000, Attempts: 1}, HTTP: provider.Client()})
	const owner = "local"
	const chats = "personal/agents/agent_primary/conversations"
	status, body := f.bearer(t, "GET", chats, "")
	var initial []conversation
	if status != http.StatusOK || json.Unmarshal(body, &initial) != nil || len(initial) != 1 {
		t.Fatalf("initial chat: %d %s", status, body)
	}
	main := job{Agent: primaryAgentID, Request: submission{Session: initial[0].ID}}
	checkBinding := func(j job, want string) {
		t.Helper()
		_, prompt, _, err := f.s.projectPrompt(ctx, owner, j)
		if err != nil || !strings.Contains(prompt, want) {
			t.Fatalf("expected %q in prompt for %s (err=%v)", want, j.Agent, err)
		}
	}
	checkBinding(main, "Device binding: unbound")
	headers := map[string]string{"Authorization": "Bearer " + f.token, "X-Device-Secret": strings.Repeat("x", 32)}
	for _, id := range []string{"home", "lab"} {
		body := obj{"deviceId": id, "runnerType": "desktop", "name": id + " machine", "tools": []obj{{"name": "clock", "parameters": obj{"type": "object"}}}}
		d := deviceTest{f, t}
		headers["X-Device-Secret"] = strings.Repeat(id, 16)
		d.request("POST", "devices/enroll", headers, body, 200)
		d.request("POST", "device/register", map[string]string{"Authorization": "Device " + headers["X-Device-Secret"]}, body, 200)
	}
	checkRequest := func(wantBinding, wantMessage string) {
		t.Helper()
		select {
		case msgs := <-requests:
			if len(msgs) < 3 || msgs[0].Role != "system" || messageText(msgs[len(msgs)-1]) != wantMessage {
				t.Fatalf("unexpected model request for %q", wantMessage)
			}
			prompt := messageText(msgs[0])
			ref := messageText(msgs[len(msgs)-2])
			id, _, _ := strings.Cut(wantBinding, " (")
			if !strings.Contains(ref, wantBinding) || !strings.Contains(prompt, id+".") || strings.Contains(prompt, wantBinding) || strings.Contains(prompt, "Device binding: unbound") {
				t.Fatalf("incorrect Runner binding in %q request, expected %q", wantMessage, wantBinding)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no model request for %q", wantMessage)
		}
	}
	if status, out := f.bearer(t, "POST", chats+"/"+initial[0].ID, `{"text":"web question"}`); status != http.StatusOK {
		t.Fatalf("send: %d %s", status, out)
	}
	checkRequest(`Assigned device: home (name "home machine", status online)`, "web question")

	created, err := f.s.agentAction(ctx, owner, main, obj{"action": "create", "name": "Lab agent", "deviceId": "lab"})
	if err != nil {
		t.Fatal(err)
	}
	k := channelKey{owner: owner, agent: created.(agentProfile).ID}
	c := &feishuConnection{ctx: ctx, config: feishuConfig{AppID: "app", Recipient: "ou_owner"}, api: lark.NewClient("app", "test-secret", lark.WithOpenBaseUrl(provider.URL))}
	feishu := feishuService{s: f.s, active: map[channelKey]*feishuConnection{k: c}}
	if err := feishu.receive(k, c, &types.NormalizedMessage{ChatType: "p2p", UserID: "ou_owner", MessageID: "om_lab", RawContentType: "text", Content: "lab question"}); err != nil {
		t.Fatal(err)
	}
	checkRequest(`Assigned device: lab (name "lab machine", status online)`, "[FEISHU] lab question")

	delegated, err := f.s.personalTool(ctx, owner, main, call{Name: "agents", Arguments: obj{
		"action": "send", "agentId": k.agent, "text": "Check the build",
	}})
	if err != nil {
		t.Fatal(err)
	}
	work := delegated.(receipt)
	checkRequest(`Assigned device: lab (name "lab machine", status online)`, "[AGENT] Check the build")
	checkRequest(`Assigned device: home (name "home machine", status online)`, "[AGENT_REPLY] Agent "+k.agent+", conversation "+work.Session+", run "+work.Run+" finished with COMPLETED. Result: OK")
	reply, err := getReceipt(ctx, f.db, owner, "result_"+work.Run)
	if err != nil || reply.Agent != primaryAgentID || reply.Session != initial[0].ID || reply.Sender != k.agent {
		t.Fatalf("delegation did not return to JAgent: %+v, %v", reply, err)
	}
	if status, out := f.call(t, "POST", "device/disconnect", map[string]string{"Authorization": "Device " + strings.Repeat("home", 16)}, ""); status != http.StatusOK {
		t.Fatalf("disconnect: %d %s", status, out)
	}
	checkBinding(main, "Assigned device: home.")
	ref, err := agentReference(ctx, f.db, owner, main)
	if err != nil || !strings.Contains(ref, `Assigned device: home (name "home machine", status offline)`) {
		t.Fatal("missing updated device status", err)
	}
}

// A queued decision belongs to the Agent after the sending HTTP request has ended.
func TestPersonalInboxAndRestart(t *testing.T) {
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q struct {
			Messages []model.Message
			Tools    []struct{ Function model.Tool }
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		if q.Messages[0].Role != "system" || len(q.Tools) < 6 {
			t.Error("missing personal Agent prompt or tools")
		}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Content: "Acknowledged"}}}})
	}))
	defer provider.Close()
	root := t.TempDir()
	db, err := store.Open(context.Background(), "sqlite:"+filepath.Join(root, "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	const token = "test-user-token"
	if _, err = db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','Local',true,$1,0)", store.Hash(token)); err != nil {
		t.Fatal(err)
	}
	client := model.Client{Config: model.Config{BaseURL: provider.URL, Model: "fixture", Window: 128000, Attempts: 1}, HTTP: &http.Client{Timeout: time.Second * 5}}
	var server *httptest.Server
	var closeServer func()
	start := func() {
		lifetime, cancel := context.WithCancel(ctx)
		handler, err := New(lifetime, db, client, Source{})
		if err != nil {
			t.Fatal(err)
		}
		server = httptest.NewServer(handler)
		closeServer = func() { cancel(); server.Close(); handler.Wait() }
	}
	start()
	defer func() { closeServer() }()
	api := func(method, path string, b any, out any) int {
		var body io.Reader
		if b != nil {
			body = bytes.NewBufferString(jsonString(b))
		}
		req, err := http.NewRequest(method, server.URL+"/api/v1/"+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if out != nil && res.StatusCode == 200 {
			if err = json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode
	}
	const base = "personal/agents/agent_primary/conversations"
	var chats []conversation
	if status := api("GET", base, nil, &chats); status != 200 || len(chats) != 1 {
		t.Fatalf("initial conversations: %d %+v", status, chats)
	}
	path := base + "/" + chats[0].ID
	var r receipt
	// The Console sends an explicit empty image list for text-only messages.
	if code := api("POST", path, obj{"text": "hello", "modelId": nil, "images": []imageRef{}, "messageId": "m1"}, &r); code != 200 {
		t.Fatalf("send: %d", code)
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		r, err = getReceipt(ctx, db, "local", "m1")
		if err != nil {
			t.Fatal(err)
		}
		if r.Status == "DONE" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("receipt: %+v", r)
		}
		time.Sleep(15 * time.Millisecond)
	}
	closeServer()
	start()
	if code := api("POST", path, obj{"text": "hello", "messageId": "m1"}, &r); code != 200 || r.Answer != "Acknowledged" {
		t.Fatalf("repeated send after restart: %d %+v", code, r)
	}
	if code := api("POST", path, obj{"text": "different", "messageId": "m1"}, nil); code != 409 {
		t.Fatalf("conflicting receipt: %d", code)
	}
	image := imageRef{Name: "pixel.gif", Type: "image/gif", URL: "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=="}
	if code := api("POST", path, obj{"text": "hello", "messageId": "m1", "images": []imageRef{image}}, nil); code != 409 {
		t.Fatalf("conflicting attachments: %d", code)
	}
	if calls.Load() != 1 {
		t.Fatalf("model calls: %d", calls.Load())
	}
	var page struct{ Messages []obj }
	if code := api("GET", path+"/history/before?limit=40", nil, &page); code != 200 || len(page.Messages) != 2 {
		t.Fatalf("persisted messages: %+v (HTTP %d)", page, code)
	}
}

func TestPersonalChatView(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	headers := d.browser("local")
	const path = "personal/agents/agent_primary/conversations"
	session := str(d.request("POST", path, headers, obj{"title": "Phone"}, 200), "sessionId")
	input := imageRef{Name: "input.gif", Type: "image/gif", URL: "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=="}
	ctx := t.Context()
	err := store.Transaction(ctx, d.db, func(tx *sql.Tx) error {
		for n := 1; n <= 42; n++ {
			id := strconv.Itoa(n)
			r := receipt{ID: id, Run: "run_" + id, Session: session, Agent: primaryAgentID, Created: int64(n), Text: "Hello", Source: "USER"}
			status, failure := "DONE", ""
			switch n {
			case 1:
				r.Source = "FEISHU"
			case 2:
				r.Images = []imageRef{input}
			case 41:
				r.Source, r.Text, status, failure = "CHECK", "private check", "FAILED", "Timeout"
			case 42:
				r.Source, r.Text = "PROJECT", "private project details"
				r.Images = []imageRef{input}
				r.ReplyTo = obj{"token": "private"}
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run)
				VALUES('local',$1,$2,$3,$4,$5,$6,'Reply',$7,$8,$9)`, r.ID, r.Agent, r.Session, r.Source, jsonString(r), status, failure, r.Created, r.Run); err != nil {
				return err
			}
		}
		j := job{Request: submission{Session: session, Run: "run_42"}}
		for _, role := range []string{"tool", "assistant"} {
			image := input
			image.Name = role + ".gif"
			if err := record(ctx, tx, "local", j, "turn", model.Message{Role: role, Content: "private"}, obj{"images": []imageRef{image}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	url := path + "/" + session
	page := d.request("GET", url+"?view=chat", headers, nil, 200)
	messages := page["messages"].([]any)
	if len(messages) != 40 || page["nextBefore"] != "3" || strings.Contains(jsonString(page), "private") {
		t.Fatal("incorrect page or leaked internal data")
	}
	check, project := messages[38].(obj), messages[39].(obj)
	if check["error"] != "Timeout" || project["text"] != "" || project["answer"] != "Reply" || project["images"] != nil ||
		!strings.Contains(jsonString(project["answerImages"]), "assistant.gif") || strings.Contains(jsonString(project), "tool.gif") {
		t.Fatalf("unexpected callback projection: %v %v", check, project)
	}
	earlier := d.request("GET", url+"?view=chat&before=3", headers, nil, 200)
	first := earlier["messages"].([]any)
	if len(first) != 2 || earlier["nextBefore"] != nil || first[0].(obj)["text"] != "Hello" || !strings.Contains(jsonString(first[1]), "input.gif") {
		t.Fatal("missing original input or incorrect pagination")
	}
	full := d.request("GET", url, headers, nil, 200)["messages"].([]any)[39].(obj)
	if full["text"] != "private project details" || full["answerImages"] != nil {
		t.Fatal("default inbox changed")
	}
}

func TestPrimaryAgentLifecycle(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	ctx := t.Context()
	owner := "local"
	headers := d.browser(owner)
	defaults := d.request("GET", "personal/defaults", headers, nil, 200)
	p, err := getProfile(ctx, d.db, owner, primaryAgentID)
	if err != nil || defaults["primaryAgentId"] != p.ID || p.Name != "JAgent" || !p.Enabled {
		t.Fatalf("unexpected primary: %+v, %v", p, err)
	}
	device := testDescriptor("desk")
	d.request("POST", "devices/enroll", map[string]string{"Authorization": "Bearer " + d.token, "X-Device-Secret": strings.Repeat("a", 48)}, device, 200)
	d.request("POST", "device/register", map[string]string{"Authorization": "Device " + strings.Repeat("a", 48)}, device, 200)
	j := job{Agent: primaryAgentID}
	change := func(op string, args obj) (any, error) {
		return d.s.personalTool(ctx, owner, j, call{Name: "harness", Arguments: obj{"action": "execute", "operation": "agents." + op, "arguments": args}})
	}
	update := func(p agentProfile, changes obj) (any, error) {
		return change("update", obj{"agentId": p.ID, "revision": float64(p.Revision), "changes": changes})
	}
	if _, err = update(p, obj{"retired": true}); err == nil {
		t.Fatal("retired JAgent")
	}
	v, err := update(p, obj{"name": "Atlas", "instructions": "Check all results."})
	if err != nil || v.(agentProfile).ID != primaryAgentID {
		t.Fatalf("self-management: %v, %v", v, err)
	}
	if _, err = update(p, obj{"name": "stale"}); err == nil {
		t.Fatal("accepted stale revision")
	}
	v, err = change("create", obj{"name": "Reviewer", "disabledTools": []any{"mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	worker := v.(agentProfile)
	if worker.Device != "desk" || worker.toolPolicy().Allows("harness", "execute") || worker.toolPolicy().Allows("agents", "create") || worker.toolPolicy().Allows("mcp", "list") {
		t.Fatalf("colleague policy: %+v", worker)
	}
	v, err = update(worker, obj{"retired": true})
	if err != nil || v.(agentProfile).Enabled {
		t.Fatalf("retirement: %v, %v", v, err)
	}
	directory, err := d.s.agentAction(ctx, owner, j, obj{"action": "discover"})
	if err != nil || strings.Contains(jsonString(directory), worker.ID) {
		t.Fatalf("retired colleague discovered: %v", directory)
	}
	v, err = update(v.(agentProfile), obj{"retired": false, "enabled": true})
	if err != nil || !v.(agentProfile).Enabled {
		t.Fatalf("restore: %v, %v", v, err)
	}
	var count int
	if err = d.db.QueryRow("SELECT COUNT(*) FROM harness_conversations WHERE owner=$1 AND agent=$2", owner, worker.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("restore lost original conversation: %d, %v", count, err)
	}
}

func TestProjectDirectoryPreservesOwnership(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	browser := d.browser("local")
	d.request("GET", "personal/defaults", browser, nil, 200)
	for _, agent := range []string{"", primaryAgentID, "agent_colleague"} {
		s := d.request("POST", "sessions?ownerAgentId="+agent, browser, obj{"title": "Project " + agent}, 200)
		d.request("POST", "sessions?ownerAgentId="+agent, browser, obj{"projectId": s["projectId"], "title": "Follow-up"}, 200)
	}
	if _, err := d.s.newProjectSession(t.Context(), "another", primaryAgentID, sessionOptions{Title: "Private"}); err != nil {
		t.Fatal(err)
	}
	for agent, want := range map[string]int{"*": 6, "": 2, primaryAgentID: 2, "agent_colleague": 2} {
		code, body := d.call(t, "GET", "sessions?ownerAgentId="+agent, browser, "")
		var results []session
		if code != 200 || json.Unmarshal(body, &results) != nil || len(results) != want {
			t.Fatalf("directory for %q: %d %s", agent, code, body)
		}
		for _, row := range results {
			if row.Title == "Private" || strings.HasPrefix(row.Project, "personal_") || (agent != "*" && row.Agent != agent) {
				t.Fatalf("unexpected project for %q: %+v", agent, row)
			}
		}
	}
}
