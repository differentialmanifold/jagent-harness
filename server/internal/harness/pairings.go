package harness

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func pairExpired() error {
	return fail(410, "PAIR_EXPIRED", "Pairing code expired, declined or already used")
}

func approvalRequired() error {
	return fail(403, "USER_APPROVAL_REQUIRED", "Approve this assistant in Settings → Advanced → External agents")
}

func pairingCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var random [8]byte
	rand.Read(random[:])
	for i, n := range random {
		random[i] = alphabet[int(n)%len(alphabet)]
	}
	return string(random[:])
}

type pairingPreview struct {
	Name     string   `json:"name"`
	Platform string   `json:"platform,omitempty"`
	Type     string   `json:"runnerType,omitempty"`
	Tools    []string `json:"tools,omitempty"`
}

func (s *Server) pairingRoutes() {
	s.route("POST /pairings/phone", browserOnly, s.phonePairing)
	s.route("POST /pairings/phone/cancel", browserOnly, s.cancelPhonePairing)
	s.route("POST /pairings/start", public, s.startPairing)
	s.route("POST /pairings/info", pairingReviewer, s.reviewPairing)
	s.route("POST /pairings/approve", pairingReviewer, s.reviewPairing)
	s.route("POST /pairings/reject", pairingReviewer, s.reviewPairing)
	s.route("POST /pairings/poll", public, s.pollPairing)
	s.route("POST /pairings/finish", public, s.finishPairing)
}

// Showing a phone QR is the signed-in user's approval. Replacing it invalidates
// the previous claim for this session. Poll and finish use the normal LOGIN flow.
func (s *Server) phonePairing(c *request) (any, error) {
	var b struct{ UserID string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	if b.UserID != c.id() {
		return nil, denied()
	}
	if requestScheme(c.Request) != "https" {
		return nil, invalid("Open the Console over HTTPS to sign in an iPhone")
	}
	session, claim := store.Hash(c.cookie), store.Secret("jdp_")
	expires := time.Now().Add(time.Minute).UnixMilli()
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(c.Context(), "DELETE FROM harness_pairings WHERE expires_at<=$1", now()); err != nil {
			return err
		}
		_, err := tx.ExecContext(c.Context(), `INSERT INTO harness_pairings(code,id,claim_hash,purpose,metadata,expires_at,user_id,session_hash)
            VALUES($1,$2,$3,'LOGIN',$4,$5,$6,$7)
            ON CONFLICT(code) DO UPDATE SET id=excluded.id,claim_hash=excluded.claim_hash,expires_at=excluded.expires_at`,
			"phone:"+session, store.Secret("pair_"), store.Hash(claim), jsonString(pairingPreview{Name: "JAgent iOS"}), expires, c.id(), session)
		return err
	})
	return obj{"claim": claim, "expiresAt": expires}, err
}

func (s *Server) cancelPhonePairing(c *request) (any, error) {
	var b struct{ Claim string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	_, err := s.db.ExecContext(c.Context(), "DELETE FROM harness_pairings WHERE code=$1 AND claim_hash=$2",
		"phone:"+store.Hash(c.cookie), store.Hash(b.Claim))
	return obj{"accepted": true}, err
}

func (s *Server) startPairing(c *request) (any, error) {
	var d struct {
		Purpose string
		pairingPreview
	}
	if err := c.body(&d); err != nil {
		return nil, err
	}
	switch d.Purpose {
	case "LOGIN":
		if !slices.Contains([]string{"Web browser", "JAgent Desktop", "JAgent iOS"}, d.Name) {
			return nil, invalid("Select a login client")
		}
		d.pairingPreview = pairingPreview{Name: d.Name}
	case "AGENT_TOKEN":
		name, err := agentTokenName(d.Name)
		if err != nil {
			return nil, err
		}
		d.pairingPreview = pairingPreview{Name: name}
	case "DEVICE":
		if strings.TrimSpace(d.Name) == "" || len(d.Name) > 128 || len(d.Platform) > 256 || !toolName.MatchString(d.Type) || len(d.Tools) == 0 || len(d.Tools) > 128 {
			return nil, invalid("Enter a device name, Runner type and tools")
		}
		for _, t := range d.Tools {
			if !toolName.MatchString(t) {
				return nil, invalid("Invalid tool name")
			}
		}
	default:
		return nil, invalid("Specify LOGIN, DEVICE or AGENT_TOKEN")
	}
	code, claim := pairingCode(), store.Secret("jdp_")
	expires := time.Now().Add(5 * time.Minute).UnixMilli()
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(c.Context(), "DELETE FROM harness_pairings WHERE expires_at<=$1", now()); err != nil {
			return err
		}
		res, err := tx.ExecContext(c.Context(), `INSERT INTO harness_pairings(code,id,claim_hash,purpose,metadata,expires_at)
            SELECT $1,$2,$3,$4,$5,$6 WHERE (SELECT COUNT(*) FROM harness_pairings)<128 ON CONFLICT DO NOTHING`,
			code, store.Secret("pair_"), store.Hash(claim), d.Purpose, jsonString(d.pairingPreview), expires)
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

func (s *Server) reviewPairing(c *request) (any, error) {
	var b struct{ Code, ID, Purpose, User, UserID string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	code := strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(b.Code)), "-", "")
	var session any
	if c.admin {
		if b.Purpose == "AGENT_TOKEN" {
			return nil, approvalRequired()
		}
		if b.User == "" {
			b.User = "local"
		}
		user, err := store.ByAccount(c.Context(), s.db, b.User)
		if err != nil {
			return nil, err
		}
		if !user.Active {
			return nil, denied()
		}
		c.user = user
	} else {
		if b.User != "" || b.UserID != "" && b.UserID != c.id() {
			return nil, denied()
		}
		session = store.Hash(c.cookie)
	}
	if strings.HasSuffix(c.URL.Path, "/info") {
		var id, purpose, raw string
		var expires int64
		err := s.db.QueryRowContext(c.Context(), `SELECT id,purpose,metadata,expires_at FROM harness_pairings
            WHERE code=$1 AND user_id IS NULL AND expires_at>$2`, code, now()).Scan(&id, &purpose, &raw, &expires)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, pairExpired()
		}
		if err != nil {
			return nil, err
		}
		if c.admin && purpose == "AGENT_TOKEN" {
			return nil, approvalRequired()
		}
		return obj{"id": id, "purpose": purpose, "device": json.RawMessage(raw), "expiresAt": expires, "user": c.user}, nil
	}
	// Bind approval to the reviewed request, purpose and account.
	if b.UserID != c.id() {
		return nil, denied()
	}
	where := " WHERE code=$1 AND id=$2 AND purpose=$3 AND expires_at>$4 AND user_id IS NULL"
	query := "DELETE FROM harness_pairings" + where
	args := []any{code, b.ID, b.Purpose, now()}
	if strings.HasSuffix(c.URL.Path, "/approve") {
		query = "UPDATE harness_pairings SET user_id=$5,session_hash=$6" + where
		args = append(args, c.id(), session)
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

// Browser approvals expire with the approving session. Operator approvals
// have no session and can authorize first-time password setup.
const livePairing = `expires_at>$2 AND (user_id IS NULL OR (
    EXISTS(SELECT 1 FROM harness_users u WHERE u.id=harness_pairings.user_id AND u.active)
    AND (session_hash IS NULL OR EXISTS(SELECT 1 FROM harness_access a WHERE a.user_id=harness_pairings.user_id
        AND a.secret_hash=harness_pairings.session_hash AND a.expires_at>$2))))`

func (s *Server) pollPairing(c *request) (any, error) {
	var b struct{ Claim string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	var owner, name sql.NullString
	var purpose string
	err := s.db.QueryRowContext(c.Context(), `SELECT purpose,user_id,(SELECT name FROM harness_users WHERE id=harness_pairings.user_id)
        FROM harness_pairings WHERE claim_hash=$1 AND `+livePairing, store.Hash(b.Claim), now()).Scan(&purpose, &owner, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, pairExpired()
	}
	if err != nil {
		return nil, err
	}
	return obj{"purpose": purpose, "approved": owner.Valid, "userId": owner.String, "name": name.String}, nil
}

func (s *Server) finishPairing(c *request) (any, error) {
	var b struct {
		Purpose, Claim, UserID string
		Device                 *device
	}
	if err := c.body(&b); err != nil {
		return nil, err
	}
	// A public code is insufficient. The private claim can be consumed just
	// once, in the transaction that issues the credential.
	var pairID, raw string
	consume := func(tx *sql.Tx) (string, bool, error) {
		var id string
		var session sql.NullString
		err := tx.QueryRowContext(c.Context(), `DELETE FROM harness_pairings WHERE claim_hash=$1 AND purpose=$3 AND user_id=$4
            AND `+livePairing+` RETURNING user_id,session_hash,metadata,id`, store.Hash(b.Claim), now(), b.Purpose, b.UserID).Scan(&id, &session, &raw, &pairID)
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, pairExpired()
		}
		if err != nil {
			return "", false, err
		}
		if r := b.Device; r != nil {
			preview := pairingPreview{Name: r.Name, Platform: r.Platform, Type: r.Type}
			for _, t := range r.Tools {
				preview.Tools = append(preview.Tools, t.Name)
			}
			if jsonString(preview) != raw {
				return "", false, pairExpired()
			}
		}
		return id, !session.Valid, nil
	}
	if b.Purpose == "LOGIN" && b.Device == nil {
		return s.startSession(c, consume)
	}
	if b.Purpose == "AGENT_TOKEN" && b.Device == nil {
		var token agentToken
		err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
			owner, operator, err := consume(tx)
			if err != nil {
				return err
			}
			if operator {
				return denied()
			}
			var preview pairingPreview
			if err := json.Unmarshal([]byte(raw), &preview); err != nil {
				return err
			}
			token = agentToken{ID: pairID, Name: preview.Name, Created: now(), Token: store.Secret(agentTokenPrefix)}
			_, err = tx.ExecContext(c.Context(), `INSERT INTO harness_agent_tokens(id,user_id,name,secret_hash,created_at)
				VALUES($1,$2,$3,$4,$5)`, token.ID, owner, token.Name, store.Hash(token.Token), token.Created)
			return err
		})
		return token, err
	}
	if b.Purpose != "DEVICE" || b.Device == nil {
		return nil, invalid("Invalid pairing purpose or descriptor")
	}
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		owner, _, err := consume(tx)
		if err != nil {
			return err
		}
		c.user.ID = owner
		return s.registerDevice(c, tx, b.Device, true)
	})
	return obj{"deviceId": b.Device.ID}, err
}
