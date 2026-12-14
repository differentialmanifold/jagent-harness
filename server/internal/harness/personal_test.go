package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	const chats = "personal/agents/mainbot/conversations"
	status, body := f.bearer(t, "GET", chats, "")
	var initial []conversation
	if status != http.StatusOK || json.Unmarshal(body, &initial) != nil || len(initial) != 1 {
		t.Fatalf("initial chat: %d %s", status, body)
	}
	main := job{Agent: mainbot, Request: submission{Session: initial[0].ID}}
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
			if len(msgs) < 2 || msgs[0].Role != "system" || messageText(msgs[len(msgs)-1]) != wantMessage {
				t.Fatalf("unexpected model request for %q", wantMessage)
			}
			prompt := messageText(msgs[0])
			if !strings.Contains(prompt, wantBinding) || strings.Contains(prompt, "Your Runner is not configured yet") || strings.Contains(prompt, "Device binding: unbound") {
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
	if status, out := f.call(t, "POST", "device/disconnect", map[string]string{"Authorization": "Device " + strings.Repeat("home", 16)}, ""); status != http.StatusOK {
		t.Fatalf("disconnect: %d %s", status, out)
	}
	checkBinding(main, `Assigned device: home (name "home machine", status offline)`)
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
	const base = "personal/agents/agent_mainbot/conversations"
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
