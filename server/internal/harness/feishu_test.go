package harness

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

// unreachableLarkClient returns a lark client whose base URL points at a closed
// local port, so the SDK's bot/v3/info lookup fails instantly instead of
// reaching the network. The channel treats a failed lookup as "no bot identity"
// and skips the self-reply filter, which keeps the delivery test hermetic.
func unreachableLarkClient(t *testing.T) *lark.Client {
	t.Helper()
	return lark.NewClient("app", "secret",
		lark.WithOpenBaseUrl("http://127.0.0.1:1"),
		lark.WithReqTimeout(time.Second),
	)
}

// directMessagePayload encodes an im.message.receive_v1 frame the way Feishu
// delivers it over the long connection: p2p chat type, a non-empty message ID,
// an open_id sender and a text body.
func directMessagePayload(t *testing.T, messageID, openID, text string) []byte {
	t.Helper()
	content, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		t.Fatal(err)
	}
	createTime := strconv.FormatInt(time.Now().UnixMilli(), 10)
	payload, err := json.Marshal(map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"event_id":    "evt_" + messageID,
			"event_type":  "im.message.receive_v1",
			"app_id":      "app",
			"tenant_key":  "tenant",
			"create_time": createTime,
		},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_id":   map[string]any{"open_id": openID, "user_id": "u_" + openID},
				"sender_type": "user",
			},
			"message": map[string]any{
				"message_id":   messageID,
				"chat_id":      "oc_chat",
				"chat_type":    "p2p",
				"message_type": "text",
				"content":      string(content),
				"create_time":  createTime,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// TestFeishuWebSocketClientWithoutEventHandlerDropsEvents pins the defect this
// branch fixes. ws/client_message.go handleDataFrame returns early while the
// client's event handler is nil, and channel.ensureMessageHandler only
// registers im.message.receive_v1 when wsClient.EventHandler() is non-nil, so a
// client built the old way can connect but never surface a single event.
func TestFeishuWebSocketClientWithoutEventHandlerDropsEvents(t *testing.T) {
	// The exact expression connect used before this fix.
	bare := larkws.NewClient("app", "secret", larkws.WithDomain(lark.FeishuBaseUrl))
	if bare.EventHandler() != nil {
		t.Fatal("precondition failed: a bare ws client unexpectedly has an event handler")
	}

	// The fixed wiring attaches one. The delivery test below is the guard for the
	// attachment itself: it dispatches through the returned dispatcher, which
	// fails with "not found handler" if the client never received it.
	_, d := newFeishuChannel(unreachableLarkClient(t), "app", "secret", lark.FeishuBaseUrl)
	if d == nil {
		t.Fatal("newFeishuChannel returned a nil dispatcher: inbound events would be dropped")
	}
}

// TestFeishuChannelDeliversInboundDirectMessage drives a synthetic p2p message
// through the dispatcher the production wiring attaches, using the same
// EventDispatcher.Do call the SDK's ws client makes for every event frame, and
// asserts it reaches the harness OnMessage callback.
func TestFeishuChannelDeliversInboundDirectMessage(t *testing.T) {
	ch, d := newFeishuChannel(unreachableLarkClient(t), "app", "secret", lark.FeishuBaseUrl)
	if d == nil {
		t.Fatal("newFeishuChannel returned a nil dispatcher")
	}

	received := make(chan *types.NormalizedMessage, 1)
	ch.OnMessage(func(_ context.Context, m *types.NormalizedMessage) error {
		received <- m
		return nil
	})

	const (
		messageID = "om_dm_1234"
		openID    = "ou_sender_1234"
		text      = "pair deadbeef"
	)
	// This is the invocation ws/client_message.go performs on every event frame.
	if _, err := d.Do(context.Background(), directMessagePayload(t, messageID, openID, text)); err != nil {
		t.Fatalf("dispatch inbound event: %v", err)
	}

	// The channel batches messages before flushing, so delivery is asynchronous.
	select {
	case m := <-received:
		if m.ChatType != "p2p" {
			t.Errorf("ChatType = %q, want %q", m.ChatType, "p2p")
		}
		if m.MessageID != messageID {
			t.Errorf("MessageID = %q, want %q", m.MessageID, messageID)
		}
		if m.UserID != openID {
			t.Errorf("UserID = %q, want %q", m.UserID, openID)
		}
		if m.Content != text {
			t.Errorf("Content = %q, want %q", m.Content, text)
		}
		if m.RawContentType != "text" {
			t.Errorf("RawContentType = %q, want %q", m.RawContentType, "text")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("OnMessage never received the inbound direct message")
	}
}

// TestFeishuReceivePairsDirectMessageAndConnects covers the pairing half: once a
// p2p message carrying the outstanding pairing code reaches receive, the sender
// becomes the paired recipient, the config row is persisted and the connection
// reports CONNECTED instead of PAIRING.
func TestFeishuReceivePairsDirectMessageAndConnects(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{ctx: ctx, db: db, model: model.Client{HTTP: &http.Client{Timeout: time.Second}}}
	k := channelKey{owner: "owner", agent: "agent"}
	const (
		code   = "pair deadbeef"
		openID = "ou_sender_1234"
	)
	c := &feishuConnection{
		ctx:     ctx,
		config:  feishuConfig{AppID: "app", Secret: "secret", Brand: "feishu"},
		status:  "PAIRING",
		code:    code,
		expires: now() + 60_000,
	}
	f := feishuService{s: s, active: map[channelKey]*feishuConnection{k: c}}

	if err := f.receive(k, c, &types.NormalizedMessage{
		ChatType:       "p2p",
		UserID:         openID,
		MessageID:      "om_dm_1234",
		Content:        code,
		RawContentType: "text",
	}); err != nil {
		t.Fatalf("receive pairing message: %v", err)
	}

	if c.config.Recipient != openID {
		t.Errorf("Recipient = %q, want %q", c.config.Recipient, openID)
	}
	if c.status != "CONNECTED" {
		t.Errorf("status = %q, want CONNECTED", c.status)
	}
	if c.code != "" || c.expires != 0 {
		t.Errorf("pairing state not cleared: code=%q expires=%d", c.code, c.expires)
	}
	var stored string
	if err := db.QueryRow("SELECT recipient FROM harness_feishu WHERE owner=$1 AND agent=$2", k.owner, k.agent).Scan(&stored); err != nil {
		t.Fatalf("read stored recipient: %v", err)
	}
	if stored != openID {
		t.Errorf("stored recipient = %q, want %q", stored, openID)
	}
}
