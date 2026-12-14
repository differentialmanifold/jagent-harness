package harness

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// Only a device credential can authenticate the execution transport.
func (s *Server) authenticateDevice(c *request, token string) error {
	if len(token) < 32 || len(token) > 256 {
		return denied()
	}
	var u store.User
	err := s.db.QueryRowContext(c.Context(), `SELECT d.id,u.id,u.name,u.active,u.created_at FROM harness_devices d
        JOIN harness_users u ON u.id=d.owner AND u.active WHERE d.secret_hash=$1 AND d.revoked_at=0`, store.Hash(token)).Scan(&c.device, &u.ID, &u.Name, &u.Active, &u.Created)
	if errors.Is(err, sql.ErrNoRows) {
		return denied()
	}
	if err != nil {
		return err
	}
	c.user, c.deviceSecret = u, token
	return nil
}

func pairExpired() error { return fail(410, "PAIR_EXPIRED", "Pairing code expired or already used") }

func pairingCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var random [8]byte
	rand.Read(random[:])
	for i, n := range random {
		random[i] = alphabet[int(n)%len(alphabet)]
	}
	return string(random[:])
}

type devicePreview struct {
	Name     string   `json:"name"`
	Platform string   `json:"platform"`
	Type     string   `json:"runnerType"`
	Tools    []string `json:"tools"`
}

func (s *Server) deviceRoutes() {
	s.route("DELETE /devices/{id}", browserOnly, s.revokeDevice)
	s.route("POST /devices/enroll", business, s.enrollDevice)
	s.route("POST /devices/pair/start", public, s.startDevicePair)
	s.route("POST /devices/pair/info", browserOnly, s.reviewDevicePair)
	s.route("POST /devices/pair/approve", browserOnly, s.reviewDevicePair)
	s.route("POST /devices/pair/reject", browserOnly, s.reviewDevicePair)
	s.route("POST /devices/pair/poll", public, s.pollDevicePair)
	s.route("POST /devices/pair/finish", public, s.finishDevicePair)
}

func (s *Server) startDevicePair(c *request) (any, error) {
	var d devicePreview
	if err := c.body(&d); err != nil {
		return nil, err
	}
	if strings.TrimSpace(d.Name) == "" || len(d.Name) > 128 || len(d.Platform) > 256 || !toolName.MatchString(d.Type) || len(d.Tools) == 0 || len(d.Tools) > 128 {
		return nil, invalid("Enter a device name, Runner type and tools")
	}
	for _, t := range d.Tools {
		if !toolName.MatchString(t) {
			return nil, invalid("Invalid tool name")
		}
	}
	code, claim := pairingCode(), store.Secret("jdp_")
	expires := time.Now().Add(5 * time.Minute).UnixMilli()
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(c.Context(), "DELETE FROM harness_device_pairs WHERE expires_at<=$1", now()); err != nil {
			return err
		}
		res, err := tx.ExecContext(c.Context(), `INSERT INTO harness_device_pairs(code,id,claim_hash,metadata,expires_at)
            SELECT $1,$2,$3,$4,$5 WHERE (SELECT COUNT(*) FROM harness_device_pairs)<128 ON CONFLICT DO NOTHING`,
			code, store.Secret("pair_"), store.Hash(claim), jsonString(d), expires)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fail(429, "PAIR_BUSY", "Please retry in a few minutes")
		}
		return nil
	})
	return obj{"code": code[:4] + "-" + code[4:], "claim": claim, "expiresAt": expires}, err
}

func (s *Server) reviewDevicePair(c *request) (any, error) {
	var b struct{ Code, ID string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	code := strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(b.Code)), "-", "")
	if strings.HasSuffix(c.URL.Path, "/info") {
		var id, raw string
		var expires int64
		err := s.db.QueryRowContext(c.Context(), `SELECT id,metadata,expires_at FROM harness_device_pairs
            WHERE code=$1 AND approved_by IS NULL AND expires_at>$2`, code, now()).Scan(&id, &raw, &expires)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, pairExpired()
		}
		if err != nil {
			return nil, err
		}
		return obj{"id": id, "device": json.RawMessage(raw), "expiresAt": expires, "user": c.user}, nil
	}
	// The review id binds confirmation to the exact request that was displayed.
	where := " WHERE code=$1 AND id=$2 AND expires_at>$3 AND approved_by IS NULL"
	query := "DELETE FROM harness_device_pairs" + where
	args := []any{code, b.ID, now()}
	if strings.HasSuffix(c.URL.Path, "/approve") {
		query = "UPDATE harness_device_pairs SET approved_by=$4" + where
		args = append(args, store.Hash(c.cookie))
	}
	res, err := s.db.ExecContext(c.Context(), query, args...)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n != 1 {
		return nil, pairExpired()
	}
	return obj{"accepted": true}, nil
}

// A short code grants no access. Only the requester holds the random claim,
// and the approving session must still be valid at redemption.
const approvingSession = `SELECT a.secret_hash FROM harness_access a JOIN harness_users u ON u.id=a.user_id
    WHERE a.kind='browser' AND a.expires_at>$2 AND u.active AND (a.credential_hash IS NULL OR a.credential_hash=u.token_hash)`

func (s *Server) pollDevicePair(c *request) (any, error) {
	var b struct{ Claim string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	var approved bool
	var id, name sql.NullString
	err := s.db.QueryRowContext(c.Context(), `SELECT p.approved_by IS NOT NULL,u.id,u.name FROM harness_device_pairs p
        LEFT JOIN harness_access a ON a.secret_hash=p.approved_by AND a.secret_hash IN (`+approvingSession+`)
        LEFT JOIN harness_users u ON u.id=a.user_id WHERE p.claim_hash=$1 AND p.expires_at>$2`, store.Hash(b.Claim), now()).Scan(&approved, &id, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, pairExpired()
	}
	if err != nil {
		return nil, err
	}
	if !approved {
		return obj{"approved": false}, nil
	}
	if !id.Valid {
		return nil, pairExpired()
	}
	return obj{"approved": true, "userId": id.String, "name": name.String}, nil
}

func (s *Server) finishDevicePair(c *request) (any, error) {
	var b struct {
		Claim, UserID string
		Device        device
	}
	if err := c.body(&b); err != nil {
		return nil, err
	}
	r := &b.Device
	preview := devicePreview{Name: r.Name, Platform: r.Platform, Type: r.Type}
	for _, t := range r.Tools {
		preview.Tools = append(preview.Tools, t.Name)
	}
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		// Compare the account confirmed locally, never accept a caller-chosen owner.
		err := tx.QueryRowContext(c.Context(), `DELETE FROM harness_device_pairs WHERE claim_hash=$1 AND expires_at>$2
            AND approved_by IN (`+approvingSession+` AND u.id=$3) AND metadata=$4
            RETURNING (SELECT user_id FROM harness_access WHERE secret_hash=approved_by)`,
			store.Hash(b.Claim), now(), b.UserID, jsonString(preview)).Scan(&c.user.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return pairExpired()
		}
		if err != nil {
			return err
		}
		return s.registerDevice(c, tx, r, true)
	})
	return obj{"deviceId": r.ID}, err
}

// A desktop client can enroll its embedded Runner with its own authenticated
// session. The local secret is generated by the SDK and never enters the UI.
func (s *Server) enrollDevice(c *request) (any, error) {
	var r device
	if err := c.body(&r); err != nil {
		return nil, err
	}
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		if err := s.registerDevice(c, tx, &r, true); err != nil {
			return err
		}
		if c.bearer != "" {
			return nil
		}
		res, err := tx.ExecContext(c.Context(), `UPDATE harness_access SET device_id=$1
            WHERE secret_hash=$2 AND user_id=$3 AND kind='browser' AND expires_at>$4`, r.ID, store.Hash(c.cookie), c.id(), now())
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return denied()
		}
		return nil
	})
	return obj{"deviceId": r.ID}, err
}

func (s *Server) revokeDevice(c *request) (any, error) {
	id := c.PathValue("id")
	owner, ctx := c.id(), c.Context()
	var runs []string
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE harness_devices SET last_seen=0,revoked_at=$1,hidden=true
            WHERE owner=$2 AND id=$3`, now(), owner, id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return sql.ErrNoRows
		}
		if _, err = tx.ExecContext(ctx, "UPDATE harness_access SET device_id=NULL WHERE user_id=$1 AND device_id=$2", owner, id); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM harness_runs WHERE owner=$1 AND device_id=$2 AND phase IN ('CLAIMED','QUEUED')`, owner, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var run string
			if err := rows.Scan(&run); err != nil {
				return err
			}
			runs = append(runs, run)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	s.signal(key(owner, "device", id))
	for _, run := range runs {
		if err := s.stopRun(ctx, owner, run); err != nil {
			return nil, err
		}
		j, err := getJob(ctx, s.db, owner, run)
		if err != nil {
			return nil, err
		}
		if j.Status == "CLAIMED" {
			if err = s.finish(ctx, owner, j, initial(j, "CANCELLED")); err != nil {
				return nil, err
			}
		}
	}
	return obj{"revoked": true}, nil
}
