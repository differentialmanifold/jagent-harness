package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	lark "github.com/larksuite/oapi-sdk-go/v3"
)

func TestFeishuOutboxOnlyDeliversToPairedRecipient(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	type message struct {
		ID        string `json:"uuid"`
		Recipient string `json:"receive_id"`
		Content   string `json:"content"`
	}
	sent := make(chan message, 8)
	reject := make(chan struct{}, 1)
	reject <- struct{}{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			fmt.Fprint(w, `{"code":0,"tenant_access_token":"test-token","expire":7200}`)
		case "/open-apis/im/v1/messages":
			select {
			case <-reject:
				fmt.Fprint(w, `{"code":999,"msg":"temporarily unavailable"}`)
				return
			default:
			}
			var m message
			if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
				t.Error(err)
			}
			sent <- m
			fmt.Fprint(w, `{"code":0,"data":{"message_id":"ack"}}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	leader := func() *feishuService {
		s := &Server{ctx: ctx, db: db, worker: testFeishuOwner(t, db)}
		k := channelKey{"u", "a"}
		c := &feishuConnection{ctx: ctx, config: feishuConfig{AppID: "app", Recipient: "ou_1"}, status: "CONNECTED", api: lark.NewClient("app", "secret", lark.WithOpenBaseUrl(api.URL))}
		return &feishuService{s: s, active: map[channelKey]*feishuConnection{k: c}}
	}
	f := leader()
	if _, err := db.Exec("INSERT INTO harness_users(id,name,token_hash,active,created_at) VALUES('u','name','hash',true,0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run) VALUES('u','msg','a','s','FEISHU','{}','DONE','hello','',0,'r')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO harness_reply_target(owner,id,app,recipient) VALUES('u','r','app','ou_1')"); err != nil {
		t.Fatal(err)
	}
	if err := f.deliver(ctx); err != nil {
		t.Fatal(err)
	}
	var retry bool
	if err := db.QueryRow("SELECT NOT delivered AND attempts=1 AND next_at>$1 FROM harness_reply_target", now()).Scan(&retry); err != nil || !retry {
		t.Fatal("expected a scheduled retry", err)
	}
	if _, err := db.Exec("UPDATE harness_reply_target SET next_at=0"); err != nil {
		t.Fatal(err)
	}
	// Simulate losing the receipt after Feishu accepted both chunks.
	if _, err := db.Exec(`CREATE TRIGGER lose_receipt BEFORE UPDATE OF delivered ON harness_reply_target BEGIN SELECT RAISE(FAIL,'lost receipt'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE harness_inbox SET answer=$1", strings.Repeat("你", 3500)+"hello"); err != nil {
		t.Fatal(err)
	}
	if err := f.deliver(ctx); err == nil || len(sent) != 2 {
		t.Fatal("expected two accepted chunks and no receipt", err, len(sent))
	}
	first, last := <-sent, <-sent
	if first.ID == "" || last.ID == "" || first.ID == last.ID || first.Recipient != "ou_1" || last.Content != `{"text":"hello"}` {
		t.Fatal("bad delivery identifiers or content")
	}
	if _, err := db.Exec("DROP TRIGGER lose_receipt"); err != nil {
		t.Fatal(err)
	}
	f = leader()
	for range 2 {
		if err := f.deliver(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 2 || <-sent != first || <-sent != last {
		t.Fatal("failover did not reuse the original UUIDs")
	}
	if _, err := db.Exec("UPDATE harness_reply_target SET recipient='ou_other',delivered=false,next_at=0"); err != nil {
		t.Fatal(err)
	}
	if err := f.deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 0 {
		t.Fatal("delivered to the wrong account")
	}
}
