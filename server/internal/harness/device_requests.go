package harness

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// Any replica may receive the reply. File transfers get a longer deadline
// and the Runner must never overwrite files on a repeated delivery.
func (s *Server) deviceRequest(ctx context.Context, owner, device, kind string, payload obj) (obj, error) {
	wait := 10 * time.Second
	if kind == "knowledgeRequest" {
		wait = time.Minute
	}
	id := store.Secret("req_")
	payload["requestId"] = id
	_, err := s.db.ExecContext(ctx, `INSERT INTO harness_device_requests(owner,device_id,id,kind,payload,retry_at,expires,result)
 VALUES($1,$2,$3,$4,$5,0,$6,'')`, owner, device, id, kind, jsonString(payload), now()+wait.Milliseconds())
	if err != nil {
		return nil, err
	}
	defer s.db.ExecContext(s.ctx, "DELETE FROM harness_device_requests WHERE owner=$1 AND device_id=$2 AND id=$3", owner, device, id)
	s.signal(key(owner, "device", device))
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout.C:
			return nil, fail(504, "RUNNER_TIMEOUT", "Device request timed out")
		case <-tick.C:
			var raw string
			err := s.db.QueryRowContext(ctx, "SELECT result FROM harness_device_requests WHERE owner=$1 AND device_id=$2 AND id=$3", owner, device, id).Scan(&raw)
			if err == sql.ErrNoRows {
				return nil, fail(504, "RUNNER_TIMEOUT", "Device request expired")
			}
			if err != nil {
				return nil, err
			}
			if raw == "" {
				continue
			}
			var out obj
			if err := json.Unmarshal([]byte(raw), &out); err != nil {
				return nil, err
			}
			if message := str(out, "error"); message != "" {
				return nil, invalid(boundedText(message, 1024))
			}
			if kind == "outputRequest" {
				content, hasContent := out["content"].(string)
				if str(out, "sessionId") != str(payload, "sessionId") || str(out, "outputId") != str(payload, "outputId") ||
					(!hasContent && out["found"] != false) || len(content) > int(asInt(payload["limit"])) {
					return nil, invalid("Invalid device output page")
				}
			}
			delete(out, "requestId")
			return out, nil
		}
	}
}

func (s *Server) pollRequest(c *request, out obj) error {
	var kind, raw string
	err := s.db.QueryRowContext(c.Context(), `UPDATE harness_device_requests SET retry_at=$4
 WHERE owner=$1 AND device_id=$2 AND retry_at<=$3 AND result='' AND id=(
 SELECT id FROM harness_device_requests WHERE owner=$1 AND device_id=$2 AND expires>$3 AND retry_at<=$3 AND result=''
 ORDER BY expires,id LIMIT 1) RETURNING kind,payload`, c.id(), c.device, now(), now()+2000).Scan(&kind, &raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	out[kind] = json.RawMessage(raw)
	return nil
}

func (s *Server) deviceResult(c *request, knowledge bool) (any, error) {
	var out obj
	if err := c.body(&out); err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(c.Context(), `UPDATE harness_device_requests SET result=$1
 WHERE owner=$2 AND device_id=$3 AND id=$4 AND expires>$5 AND result=''
 AND (kind='knowledgeRequest')=$6`, jsonString(out), c.id(), c.device, str(out, "requestId"), now(), knowledge)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	return obj{"accepted": n == 1}, err
}
