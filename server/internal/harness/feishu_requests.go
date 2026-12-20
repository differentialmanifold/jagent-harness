package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// Only the elected instance owns sockets, in-progress pairing and delivery.
// The conditional update of a single shared row serializes elections.
func (f *feishuService) elect(ctx context.Context) error {
	s := f.s
	if f.leader.Load() {
		return nil
	}
	var current string
	if err := s.db.QueryRowContext(ctx, "SELECT feishu_worker FROM harness_cluster WHERE id=1").Scan(&current); err != nil {
		return err
	}
	if current != s.worker {
		res, err := s.db.ExecContext(ctx, `UPDATE harness_cluster SET feishu_worker=$1
 WHERE id=1 AND feishu_worker=$2 AND NOT EXISTS (SELECT 1 FROM harness_instances WHERE id=$2)
 AND EXISTS (SELECT 1 FROM harness_instances WHERE id=$1)`, s.worker, current)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
	}
	if !f.leader.CompareAndSwap(false, true) {
		return nil
	}
	if err := f.restore(); err != nil {
		f.leader.Store(false)
		return err
	}
	return nil
}

func (f *feishuService) assigned(ctx context.Context) (string, error) {
	var id string
	err := f.s.db.QueryRowContext(ctx, `SELECT feishu_worker FROM harness_cluster c JOIN harness_instances i ON i.id=c.feishu_worker WHERE c.id=1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fail(503, "FEISHU_UNAVAILABLE", "Feishu is changing instances. Retry shortly.")
	}
	return id, err
}

func (f *feishuService) checkLeader(ctx context.Context) error {
	return checkHeartbeat(f.s.db.QueryRowContext(ctx, `SELECT i.heartbeat,CURRENT_TIMESTAMP
 FROM harness_cluster c JOIN harness_instances i ON i.id=c.feishu_worker WHERE c.id=1 AND c.feishu_worker=$1`, f.s.worker))
}

type feishuCommand struct {
	Action, Name, AppID, AppSecret, Brand, MessageID string
}
type feishuReply struct {
	Value obj
	Error *problem
}

func (f *feishuService) routes() {
	const base = "/personal/agents/{agent}/feishu"
	for _, action := range []string{"", "register", "connect", "reconnect", "disconnect", "retry"} {
		pattern := "GET " + base
		if action != "" {
			pattern = "POST " + base + "/" + action
		}
		f.s.personalRoute(pattern, func(r *request, p agentProfile) (any, error) {
			var cmd feishuCommand
			if action == "connect" || action == "retry" {
				if err := r.body(&cmd); err != nil {
					return nil, err
				}
			}
			cmd.Action, cmd.Name = action, p.Name
			if action == "connect" {
				if cmd.Brand == "" {
					cmd.Brand = "feishu"
				}
				if strings.TrimSpace(cmd.AppID) == "" || len(cmd.AppID) > 256 || cmd.AppSecret == "" || len(cmd.AppSecret) > 512 || cmd.Brand != "lark" && cmd.Brand != "feishu" {
					return nil, invalid("Invalid Feishu app credentials or brand")
				}
			}
			ctx := r.Context()
			k := channelKey{r.id(), p.ID}
			id, err := f.assigned(ctx)
			if err != nil {
				return nil, err
			}
			if id == f.s.worker {
				return f.handle(ctx, k, cmd)
			}
			return f.forward(ctx, id, k, cmd)
		})
	}
}

func (f *feishuService) handle(ctx context.Context, k channelKey, cmd feishuCommand) (obj, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkLeader(ctx); err != nil {
		return nil, err
	}
	switch cmd.Action {
	case "connect", "reconnect":
		v := feishuConfig{AppID: cmd.AppID, Secret: cmd.AppSecret, Brand: cmd.Brand}
		if cmd.Action == "reconnect" {
			var err error
			v, err = f.config(ctx, k)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, invalid("Connect a Feishu app first")
			}
			if err != nil {
				return nil, err
			}
		}
		if err := f.connect(k, f.replace(k, "CONNECTING"), v); err != nil {
			return nil, err
		}
	case "register", "disconnect":
		if _, err := f.s.db.ExecContext(ctx, "UPDATE harness_feishu SET enabled=false WHERE owner=$1 AND agent=$2", k.owner, k.agent); err != nil {
			return nil, err
		}
		if c := f.active[k]; c != nil {
			c.cancel()
			delete(f.active, k)
		}
		if cmd.Action == "register" {
			c := f.replace(k, "REGISTERING")
			f.s.wg.Add(1)
			go f.register(k, cmd.Name, c)
		}
	case "retry":
		m, err := getReceipt(ctx, f.s.db, k.owner, cmd.MessageID)
		if err != nil || m.Agent != k.agent {
			return nil, invalid("Message not found")
		}
		_, err = f.s.db.ExecContext(ctx, "UPDATE harness_reply_target SET attempts=0,next_at=0,problem='' WHERE owner=$1 AND id=$2", k.owner, m.Run)
		return nil, err
	}
	return f.snapshot(ctx, k)
}

// A load balancer can send settings requests to any replica. Target one
// election only. Never replay a registration or connect on a new leader.
func (f *feishuService) forward(ctx context.Context, worker string, k channelKey, cmd feishuCommand) (obj, error) {
	id := store.Secret("feishu_")
	db := f.s.db
	_, err := db.ExecContext(ctx, `INSERT INTO harness_feishu_requests(id,worker_id,owner,agent,payload,result,expires)
 VALUES($1,$2,$3,$4,$5,'',$6)`, id, worker, k.owner, k.agent, jsonString(cmd), now()+10000)
	if err != nil {
		return nil, err
	}
	defer db.ExecContext(f.s.ctx, "DELETE FROM harness_feishu_requests WHERE id=$1", id)
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, fail(504, "FEISHU_TIMEOUT", "Feishu settings request timed out")
		case <-tick.C:
			var raw string
			err := db.QueryRowContext(ctx, "SELECT result FROM harness_feishu_requests WHERE id=$1", id).Scan(&raw)
			if err != nil {
				return nil, err
			}
			if raw == "" {
				continue
			}
			var reply feishuReply
			if err := json.Unmarshal([]byte(raw), &reply); err != nil {
				return nil, err
			}
			if reply.Error != nil {
				return nil, reply.Error
			}
			return reply.Value, nil
		}
	}
}

func (f *feishuService) serveRequests() {
	defer f.s.wg.Done()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-f.s.ctx.Done():
			return
		case <-tick.C:
			if err := f.processRequests(f.s.ctx); err != nil && f.s.ctx.Err() == nil {
				log.Print("Feishu settings: ", err)
			}
		}
	}
}
func (f *feishuService) processRequests(ctx context.Context) error {
	s := f.s
	rows, err := s.db.QueryContext(ctx, `SELECT id,owner,agent,payload FROM harness_feishu_requests
 WHERE worker_id=$1 AND expires>$2 AND payload<>'' ORDER BY expires,id LIMIT 32`, s.worker, now())
	if err != nil {
		return err
	}
	type request struct {
		id, raw string
		k       channelKey
	}
	var pending []request
	for rows.Next() {
		var r request
		if err := rows.Scan(&r.id, &r.k.owner, &r.k.agent, &r.raw); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range pending {
		// Clear sensitive input before starting the action.
		res, err := s.db.ExecContext(ctx, "UPDATE harness_feishu_requests SET payload='' WHERE id=$1 AND payload<>'' AND expires>$2", r.id, now())
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			continue
		}
		var cmd feishuCommand
		if err = json.Unmarshal([]byte(r.raw), &cmd); err != nil {
			return err
		}
		value, err := f.handle(ctx, r.k, cmd)
		reply := feishuReply{Value: value}
		if err != nil {
			reply.Error = problemFor(err)
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE harness_feishu_requests SET result=$1 WHERE id=$2", jsonString(reply), r.id); err != nil {
			return err
		}
	}
	return nil
}
