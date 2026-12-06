package harness

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/channel"
	"github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkdispatcher "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/scene/registration"
	im "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/larksuite/oapi-sdk-go/v3/ws"
)

type channelKey struct{ owner, agent string }
type feishuConfig struct {
	AppID, Secret, Brand, Recipient, Session string
	Enabled                                  bool
}
type feishuConnection struct {
	ctx                        context.Context
	cancel                     context.CancelFunc
	config                     feishuConfig
	status, problem, url, code string
	expires                    int64
	reactionWarning            bool
	channel                    types.Channel
	api                        *lark.Client
}
type feishuService struct {
	s      *Server
	mu     sync.Mutex
	active map[channelKey]*feishuConnection
}

const configQuery = "SELECT app,secret,brand,recipient,session,enabled FROM harness_feishu WHERE owner=$1 AND agent=$2"

func (f *feishuService) config(ctx context.Context, k channelKey) (feishuConfig, error) {
	var v feishuConfig
	err := f.s.db.QueryRowContext(ctx, configQuery, k.owner, k.agent).Scan(&v.AppID, &v.Secret, &v.Brand, &v.Recipient, &v.Session, &v.Enabled)
	return v, err
}
func saveChannel(ctx context.Context, tx *sql.Tx, k channelKey, v feishuConfig) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO harness_feishu(owner,agent,app,secret,brand,recipient,session,enabled) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(owner,agent) DO UPDATE SET app=excluded.app,secret=excluded.secret,brand=excluded.brand,recipient=excluded.recipient,session=excluded.session,enabled=excluded.enabled`, k.owner, k.agent, v.AppID, v.Secret, v.Brand, v.Recipient, v.Session, v.Enabled)
	return err
}
func (f *feishuService) snapshot(ctx context.Context, k channelKey) (obj, error) {
	v, err := f.config(ctx, k)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	out := obj{"configured": err == nil, "available": true, "status": "DISCONNECTED"}
	if err == nil {
		out["appId"] = v.AppID
		out["paired"] = v.Recipient != ""
		if _, err := getConversation(ctx, f.s.db, k.owner, k.agent, v.Session); err == nil {
			out["sessionId"] = v.Session
		}
	}
	if c := f.active[k]; c != nil {
		out["status"] = c.status
		out["error"] = c.problem
		out["authorizationUrl"] = c.url
		out["expiresAt"] = c.expires
		out["pairCode"] = c.code
		if c.reactionWarning {
			out["reactionWarning"] = "Check the app's im:message.reactions:write_only permission."
		}
	}
	return out, nil
}
func (f *feishuService) replace(k channelKey, status string) *feishuConnection {
	if c := f.active[k]; c != nil {
		c.cancel()
	}
	ctx, cancel := context.WithCancel(f.s.ctx)
	c := &feishuConnection{ctx: ctx, cancel: cancel, status: status}
	f.active[k] = c
	return c
}
func (f *feishuService) connect(k channelKey, c *feishuConnection, v feishuConfig) error {
	err := store.Transaction(c.ctx, f.s.db, func(tx *sql.Tx) error {
		_, err := getConversation(c.ctx, tx, k.owner, k.agent, v.Session)
		if errors.Is(err, sql.ErrNoRows) {
			conv, err := newConversation(c.ctx, tx, k.owner, k.agent, "Feishu")
			if err != nil {
				return err
			}
			v.Session = conv.ID
		} else if err != nil {
			return err
		}
		v.Enabled = true
		return saveChannel(c.ctx, tx, k, v)
	})
	if err != nil {
		return err
	}
	c.config = v
	c.status = "CONNECTING"
	c.url = ""
	c.expires = 0
	if v.Recipient == "" {
		var code [6]byte
		rand.Read(code[:])
		c.code = fmt.Sprintf("pair %x", code)
		c.expires = time.Now().Add(10 * time.Minute).UnixMilli()
	}
	domain := lark.FeishuBaseUrl
	if v.Brand == "lark" {
		domain = lark.LarkBaseUrl
	}
	api := lark.NewClient(v.AppID, v.Secret, lark.WithOpenBaseUrl(domain))
	ch, _ := newFeishuChannel(api, v.AppID, v.Secret, domain)
	c.channel = ch
	c.api = api
	change := func(fn func()) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.active[k] == c {
			fn()
		}
	}
	ready := func() {
		change(func() {
			c.status = "CONNECTED"
			if c.config.Recipient == "" {
				c.status = "PAIRING"
			}
		})
	}
	ch.OnReady(ready)
	ch.OnReconnected(ready)
	ch.OnReconnecting(func() { change(func() { c.status = "RECONNECTING" }) })
	ch.OnError(func(error) { change(func() { c.problem = "Check the bot permissions and connection settings." }) })
	ch.OnMessage(func(_ context.Context, m *types.NormalizedMessage) error { return f.receive(k, c, m) })
	f.s.wg.Add(1)
	go func() {
		defer f.s.wg.Done()
		err := ch.Start(c.ctx)
		if err != nil && c.ctx.Err() == nil {
			change(func() {
				c.status = "ERROR"
				c.problem = "Could not connect the app. Check its credentials and network."
			})
		}
	}()
	return nil
}

// newFeishuChannel builds the channel and the WebSocket long connection behind it.
//
// The dispatcher is not optional. The SDK's ws client discards every inbound event
// frame while its event handler is nil (ws/client_message.go handleDataFrame), and
// channel.OnMessage only registers its im.message.receive_v1 handler when
// wsClient.EventHandler() is non-nil (channel/channel.go ensureMessageHandler).
// Building the client without WithEventHandler therefore yields a bot that
// connects and reports CONNECTED/PAIRING but never delivers a single message.
//
// The verification token and encrypt key stay empty: the long-connection transport
// is authenticated by the app credentials at the WebSocket layer, not by the
// per-event webhook signature those fields gate.
func newFeishuChannel(api *lark.Client, appID, secret, domain string) (types.Channel, *larkdispatcher.EventDispatcher) {
	d := larkdispatcher.NewEventDispatcher("", "")
	return channel.NewChannel(api, ws.NewClient(appID, secret,
		ws.WithDomain(domain),
		ws.WithEventHandler(d),
	)), d
}

func (f *feishuService) register(k channelKey, name string, c *feishuConnection) {
	defer f.s.wg.Done()
	preset := false
	result, err := registration.RegisterApp(c.ctx, &registration.Options{Source: "jagent-harness", AppPreset: &registration.AppPreset{Name: name, Desc: "Personal Agent powered by JAgentHarness"}, Addons: &registration.AppAddons{Preset: &preset, Scopes: registration.AppAddonsScopes{Tenant: []string{"im:message:send_as_bot", "im:message.p2p_msg:readonly", "im:message.reactions:write_only"}}, Events: registration.AppAddonsEvents{Items: registration.AppAddonsEventItems{Tenant: []string{"im.message.receive_v1"}}}}, OnQRCode: func(info *registration.QRCodeInfo) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.active[k] == c {
			c.url = info.URL
			c.expires = now() + int64(info.ExpireIn)*1000
			c.status = "AWAITING_AUTHORIZATION"
		}
	}})
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.active[k] != c {
		return
	}
	if err == nil {
		v := feishuConfig{AppID: result.ClientID, Secret: result.ClientSecret, Brand: "feishu"}
		if result.UserInfo != nil {
			v.Recipient = result.UserInfo.OpenID
			v.Brand = result.UserInfo.TenantBrand
		}
		err = f.connect(k, c, v)
	}
	if err != nil {
		c.status = "ERROR"
		c.url = ""
		c.expires = 0
		c.problem = "Registration could not complete. Try again or connect an existing app."
	}
}
func (f *feishuService) receive(k channelKey, c *feishuConnection, m *types.NormalizedMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.active[k] != c || m.ChatType != "p2p" || m.UserID == "" || m.MessageID == "" {
		return nil
	}
	v := c.config
	if v.Recipient == "" {
		if c.code == "" || c.expires < now() || strings.TrimSpace(m.Content) != c.code {
			return nil
		}
		v.Recipient = m.UserID
		if err := store.Transaction(c.ctx, f.s.db, func(tx *sql.Tx) error { return saveChannel(c.ctx, tx, k, v) }); err != nil {
			return err
		}
		c.config = v
		c.code = ""
		c.expires = 0
		c.status = "CONNECTED"
		return nil
	}
	if v.Recipient != m.UserID || m.RawContentType != "text" && m.RawContentType != "post" || strings.TrimSpace(m.Content) == "" {
		return nil
	}
	p, err := getAgent(c.ctx, f.s.db, k.owner, k.agent)
	if err != nil || !p.Enabled {
		return err
	}
	text := []rune(m.Content)
	if len(text) > 32000 {
		text = text[:32000]
	}
	r := receipt{ID: "feishu_" + store.Hash(v.AppID+":"+m.MessageID), Run: store.Secret("run_"), Agent: k.agent, Session: v.Session, Sender: m.UserID, Source: "FEISHU", Text: string(text)}
	var duplicate bool
	err = store.Transaction(c.ctx, f.s.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(c.ctx, "SELECT EXISTS(SELECT 1 FROM harness_inbox WHERE owner=$1 AND id=$2)", k.owner, r.ID).Scan(&duplicate); err != nil || duplicate {
			return err
		}
		if _, err := getConversation(c.ctx, tx, k.owner, k.agent, v.Session); errors.Is(err, sql.ErrNoRows) {
			conv, err := newConversation(c.ctx, tx, k.owner, k.agent, "Feishu")
			if err != nil {
				return err
			}
			v.Session = conv.ID
			r.Session = v.Session
			if err := saveChannel(c.ctx, tx, k, v); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := enqueue(c.ctx, tx, k.owner, r); err != nil {
			return err
		}
		_, err := tx.ExecContext(c.ctx, "INSERT INTO harness_reply_target(owner,id,app,recipient) VALUES($1,$2,$3,$4)", k.owner, r.Run, v.AppID, m.UserID)
		return err
	})
	if err != nil || duplicate {
		return err
	}
	c.config = v
	f.s.signal("personal-work")
	f.s.wg.Add(1)
	go f.processing(k, c, r.ID, m.MessageID)
	return nil
}

func (f *feishuService) processing(k channelKey, c *feishuConnection, inbox, message string) {
	defer f.s.wg.Done()
	warning := func(b bool) { f.mu.Lock(); defer f.mu.Unlock(); c.reactionWarning = b }
	api := c.api.Im.V1.MessageReaction
	created, err := api.Create(c.ctx, im.NewCreateMessageReactionReqBuilder().MessageId(message).Body(im.NewCreateMessageReactionReqBodyBuilder().ReactionType(im.NewEmojiBuilder().EmojiType("Typing").Build()).Build()).Build())
	if err != nil || !created.Success() || created.Data == nil || created.Data.ReactionId == nil {
		warning(true)
		return
	}
	warning(false)
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-timer.C:
		}
		r, err := getReceipt(c.ctx, f.s.db, k.owner, inbox)
		if err == nil && r.Status != "DONE" && r.Status != "FAILED" {
			continue
		}
		removed, err := api.Delete(c.ctx, im.NewDeleteMessageReactionReqBuilder().MessageId(message).ReactionId(*created.Data.ReactionId).Build())
		warning(err != nil || !removed.Success())
		return
	}
}
func inheritReply(ctx context.Context, tx *sql.Tx, owner, parent, id string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO harness_reply_target(owner,id,app,recipient) SELECT owner,$1,app,recipient FROM harness_reply_target WHERE owner=$2 AND id=$3 ON CONFLICT DO NOTHING", id, owner, parent)
	return err
}
func (f *feishuService) deliver(ctx context.Context) error {
	rows, err := f.s.db.QueryContext(ctx, `SELECT t.owner,i.agent,t.id,t.app,t.recipient,t.attempts,i.answer,i.error FROM harness_reply_target t JOIN harness_inbox i ON i.owner=t.owner AND i.run=t.id JOIN harness_users u ON u.id=t.owner AND u.active WHERE i.status IN ('DONE','FAILED') AND i.source NOT IN ('AGENT','LEARNING') AND NOT t.delivered AND t.attempts<5 AND t.next_at<=$1`, now())
	if err != nil {
		return err
	}
	type item struct {
		k                                   channelKey
		id, app, recipient, answer, problem string
		attempts                            int
	}
	var pending []item
	for rows.Next() {
		var i item
		if err = rows.Scan(&i.k.owner, &i.k.agent, &i.id, &i.app, &i.recipient, &i.attempts, &i.answer, &i.problem); err != nil {
			break
		}
		pending = append(pending, i)
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, i := range pending {
		f.mu.Lock()
		c := f.active[i.k]
		if c == nil || c.status != "CONNECTED" {
			f.mu.Unlock()
			continue
		}
		match := c.config.AppID == i.app && c.config.Recipient == i.recipient
		transport := c.channel
		f.mu.Unlock()
		message := strings.TrimSpace(i.answer + "\n" + i.problem)
		var deliveryErr error
		issue := ""
		if !match {
			issue = "The linked Feishu account changed. The reply is available in the Console."
		} else if message != "" {
			call, cancel := context.WithTimeout(c.ctx, 30*time.Second)
			result, err := transport.Send(call, &types.SendInput{ReceiveID: i.recipient, Text: message})
			cancel()
			deliveryErr = err
			if err == nil && result != nil {
				deliveryErr = result.Error
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if deliveryErr != nil {
			issue = "Feishu delivery failed. Check the connection and permissions."
			i.attempts++
		}
		_, err = f.s.db.ExecContext(ctx, "UPDATE harness_reply_target SET delivered=$1,attempts=$2,next_at=$3,problem=$4 WHERE owner=$5 AND id=$6", deliveryErr == nil, i.attempts, now()+int64(5000<<i.attempts), issue, i.k.owner, i.id)
		if err != nil {
			return err
		}
	}
	return nil
}
func (s *Server) startFeishu() error {
	f := &feishuService{s: s, active: map[channelKey]*feishuConnection{}}
	const base = "/personal/agents/{agent}/feishu"
	for _, action := range []string{"", "register", "connect", "reconnect", "disconnect", "retry"} {
		pattern := "GET " + base
		if action != "" {
			pattern = "POST " + base + "/" + action
		}
		s.personalRoute(pattern, func(r *request, p agentProfile) (any, error) {
			ctx := r.Context()
			k := channelKey{r.id(), p.ID}
			f.mu.Lock()
			defer f.mu.Unlock()
			var err error
			switch action {
			case "connect", "reconnect":
				var v feishuConfig
				if action == "connect" {
					var b struct{ AppID, AppSecret, Brand string }
					if err = r.body(&b); err != nil {
						return nil, err
					}
					v = feishuConfig{AppID: b.AppID, Secret: b.AppSecret, Brand: b.Brand}
					if v.Brand == "" {
						v.Brand = "feishu"
					}
					if strings.TrimSpace(v.AppID) == "" || len(v.AppID) > 256 || v.Secret == "" || len(v.Secret) > 512 || v.Brand != "lark" && v.Brand != "feishu" {
						return nil, invalid("Invalid Feishu app credentials or brand")
					}
				} else {
					v, err = f.config(ctx, k)
					if errors.Is(err, sql.ErrNoRows) {
						return nil, invalid("Connect a Feishu app first")
					}
					if err != nil {
						return nil, err
					}
				}
				err = f.connect(k, f.replace(k, "CONNECTING"), v)
			case "register", "disconnect":
				_, err = s.db.ExecContext(ctx, "UPDATE harness_feishu SET enabled=false WHERE owner=$1 AND agent=$2", k.owner, k.agent)
				if err != nil {
					return nil, err
				}
				if c := f.active[k]; c != nil {
					c.cancel()
					delete(f.active, k)
				}
				if action == "register" {
					c := f.replace(k, "REGISTERING")
					s.wg.Add(1)
					go f.register(k, p.Name, c)
				}
			case "retry":
				var b struct{ MessageID string }
				if err = r.body(&b); err != nil {
					return nil, err
				}
				m, err := getReceipt(ctx, s.db, k.owner, b.MessageID)
				if err != nil || m.Agent != k.agent {
					return nil, invalid("Message not found")
				}
				_, err = s.db.ExecContext(ctx, "UPDATE harness_reply_target SET attempts=0,next_at=0,problem='' WHERE owner=$1 AND id=$2", k.owner, m.Run)
				return nil, err
			}
			if err != nil {
				return nil, err
			}
			return f.snapshot(ctx, k)
		})
	}
	rows, err := s.db.QueryContext(s.ctx, "SELECT owner,agent FROM harness_feishu WHERE enabled")
	if err != nil {
		return err
	}
	var keys []channelKey
	for rows.Next() {
		var k channelKey
		if err = rows.Scan(&k.owner, &k.agent); err != nil {
			break
		}
		keys = append(keys, k)
	}
	rows.Close()
	if err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	for _, k := range keys {
		v, err := f.config(s.ctx, k)
		if err == nil {
			err = f.connect(k, f.replace(k, "CONNECTING"), v)
		}
		if err != nil {
			f.mu.Unlock()
			return fmt.Errorf("restore Feishu channel: %w", err)
		}
	}
	f.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-tick.C:
				if err := f.deliver(s.ctx); err != nil && s.ctx.Err() == nil {
					log.Printf("Feishu outbox: %v", err)
				}
			}
		}
	}()
	return nil
}
