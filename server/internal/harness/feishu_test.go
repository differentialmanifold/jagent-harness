package harness

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/channel"
	"github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

func TestFeishuSocketDeliversPairingMessage(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	k := channelKey{owner: "owner", agent: "agent"}
	c := &feishuConnection{ctx: ctx, status: "PAIRING", code: "pair 123456", expires: time.Now().Add(time.Minute).UnixMilli()}
	f := feishuService{s: &Server{db: db, worker: testFeishuOwner(t, db)}, active: map[channelKey]*feishuConnection{k: c}}

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			io.WriteString(w, `{"code":0,"tenant_access_token":"test-token","expire":7200}`)
		case "/open-apis/bot/v3/info":
			io.WriteString(w, `{"code":0,"bot":{"open_id":"ou_bot"}}`)
		default:
			t.Errorf("unexpected SDK request to %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	socket := newFeishuSocket("test-app", "test-secret", api.URL)
	ch := channel.NewChannel(lark.NewClient("test-app", "test-secret", lark.WithOpenBaseUrl(api.URL)), socket)
	done := make(chan error, 1)
	ch.OnMessage(func(_ context.Context, m *types.NormalizedMessage) error {
		done <- f.receive(k, c, m)
		return nil
	})
	event := fmt.Sprintf(`{
		"schema":"2.0","header":{"event_id":"evt_pair","event_type":"im.message.receive_v1"},
		"event":{
			"sender":{"sender_id":{"open_id":"ou_owner","user_id":"user_owner"},"sender_type":"user"},
			"message":{"message_id":"om_pair","chat_id":"oc_chat","chat_type":"p2p","message_type":"text",
				"create_time":"%d","content":"{\"text\":\"pair 123456\"}"}
		}
	}`, now())
	if socket.EventHandler() == nil {
		t.Fatal("socket has no inbound event dispatcher")
	}
	if _, err := socket.EventHandler().Do(ctx, []byte(event)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("pairing message never reached receive")
	}
	stored, err := f.config(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Recipient != "ou_owner" || c.status != "CONNECTED" || c.code != "" || c.expires != 0 {
		t.Fatalf("pair result: recipient=%q status=%q code=%q expires=%d", stored.Recipient, c.status, c.code, c.expires)
	}
}

func testFeishuOwner(t *testing.T, db *sql.DB) string {
	t.Helper()
	id := testWorker(t, db)
	if _, err := db.Exec("UPDATE harness_cluster SET feishu_worker=$1", id); err != nil {
		t.Fatal(err)
	}
	return id
}
func testWorker(t *testing.T, db *sql.DB) string {
	t.Helper()
	id := store.Secret("instance_")
	if _, err := db.Exec("INSERT INTO harness_instances(id,heartbeat) VALUES($1,$2)", id, now()); err != nil {
		t.Fatal(err)
	}
	return id
}
