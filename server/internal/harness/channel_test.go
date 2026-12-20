package harness

import (
	"context"

	"errors"
	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"github.com/larksuite/oapi-sdk-go/v3/channel/types"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

type testChannel struct {
	types.Channel
	messages []string
	fail     bool
}

func (c *testChannel) Send(_ context.Context, in *types.SendInput) (*types.SendResult, error) {
	if c.fail {
		return nil, errors.New("offline")
	}
	c.messages = append(c.messages, in.ReceiveID+" "+in.Text)
	return &types.SendResult{}, nil
}
func TestFeishuOutboxOnlyDeliversToPairedRecipient(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{ctx: ctx, db: db, worker: testFeishuOwner(t, db), model: model.Client{HTTP: &http.Client{Timeout: time.Second}}}
	k := channelKey{"u", "a"}
	ch := &testChannel{}
	f := feishuService{s: s, active: map[channelKey]*feishuConnection{k: {ctx: ctx, config: feishuConfig{AppID: "app", Recipient: "ou_1"}, status: "CONNECTED", channel: ch}}}
	if _, err := db.Exec("INSERT INTO harness_users(id,name,token_hash,active,created_at) VALUES('u','name','hash',true,0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO harness_inbox(owner,id,agent,session,source,body,status,answer,error,created,run) VALUES('u','msg','a','s','FEISHU','{}','DONE','hello','',0,'r')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO harness_reply_target(owner,id,app,recipient) VALUES('u','r','app','ou_1')"); err != nil {
		t.Fatal(err)
	}
	ch.fail = true
	if err = f.deliver(ctx); err != nil {
		t.Fatal(err)
	}
	var delivered bool
	var count int
	var next int64
	if err = db.QueryRow("SELECT delivered,attempts,next_at FROM harness_reply_target").Scan(&delivered, &count, &next); err != nil || delivered || count != 1 || next < now() {
		t.Fatalf("retry state %v %d %d %v", delivered, count, next, err)
	}
	ch.fail = false
	db.Exec("UPDATE harness_reply_target SET next_at=0")
	if err = f.deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if err = f.deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if len(ch.messages) != 1 || ch.messages[0] != "ou_1 hello" {
		t.Fatal(ch.messages)
	}
	db.Exec("UPDATE harness_reply_target SET recipient='ou_other',delivered=false,next_at=0")
	if err = f.deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if len(ch.messages) != 1 {
		t.Fatal("delivered to the wrong account")
	}
}
