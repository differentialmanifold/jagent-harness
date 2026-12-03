package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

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
