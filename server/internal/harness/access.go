package harness

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

const browserTTL = 30 * 24 * time.Hour

func (s *Server) accessRoutes() {
	s.route("GET /access/tokens", browserOnly, s.listAgentTokens)
	s.route("DELETE /access/tokens/{id}", browserOnly, s.revokeAgentToken)
	s.route("GET /access/identity", bearerOnly, func(c *request) (any, error) { return c.user, nil })
	s.route("GET /access/status", public, func(c *request) (any, error) {
		result := obj{"authenticated": false, "registrationEnabled": s.registrationEnabled, "defaultDeviceOnline": false, "insecure": requestScheme(c.Request) != "https"}
		user, err := s.requestUser(c, business)
		if errors.Is(err, sql.ErrNoRows) {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		online, err := s.defaultDeviceOnline(c.Context(), user.ID)
		if err != nil {
			return nil, err
		}
		if user.OriginDevice != "" {
			result["originDeviceId"] = user.OriginDevice
		}
		result["user"] = user
		result["authenticated"] = true
		result["defaultDeviceOnline"] = online
		return result, nil
	})
	s.route("POST /access/register", public, s.registerAccount)
	s.route("POST /access/login", public, s.login)
	s.route("POST /access/setup", browserOnly, s.updatePassword)
	s.route("POST /access/password", browserOnly, s.updatePassword)
	s.route("GET /access/sessions", browserOnly, func(c *request) (any, error) {
		rows, err := s.db.QueryContext(c.Context(), `SELECT secret_hash,expires_at FROM harness_access WHERE user_id=$1 AND expires_at>$2 ORDER BY expires_at DESC`, c.id(), now())
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		sessions := []obj{}
		for rows.Next() {
			var id string
			var expires int64
			if err := rows.Scan(&id, &expires); err != nil {
				return nil, err
			}
			sessions = append(sessions, obj{"id": id, "expiresAt": expires, "current": id == store.Hash(c.cookie)})
		}
		return sessions, rows.Err()
	})
	s.route("DELETE /access/sessions/{id}", browserOnly, func(c *request) (any, error) {
		id := c.PathValue("id")
		_, err := s.db.ExecContext(c.Context(), "DELETE FROM harness_access WHERE secret_hash=$1 AND user_id=$2", id, c.id())
		if err == nil && id == store.Hash(c.cookie) {
			setSessionCookie(c, "", -1)
		}
		return obj{"revoked": true}, err
	})
}

func setSessionCookie(c *request, value string, age int) {
	http.SetCookie(c.w, &http.Cookie{Name: "jagent_session", Path: "/", Value: value, HttpOnly: true, Secure: requestScheme(c.Request) == "https", SameSite: http.SameSiteStrictMode, MaxAge: age})
}

// A login always gets its own session. Devices are enrolled separately.
func (s *Server) startSession(c *request, grant func(*sql.Tx) (string, bool, error)) (any, error) {
	old, err := store.ByCookie(c.Context(), s.db, c.cookie)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	secret := store.Secret("jhs_")
	err = store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		owner, setup, err := grant(tx)
		if err != nil {
			return err
		}
		if old.ID != "" && old.ID != owner {
			return fail(409, "DIFFERENT_USER", "Sign out before switching accounts")
		}
		_, err = tx.ExecContext(c.Context(), `INSERT INTO harness_access(secret_hash,user_id,expires_at,can_setup)
            VALUES($1,$2,$3,$4)`, store.Hash(secret), owner, time.Now().Add(browserTTL).UnixMilli(), setup)
		return err
	})
	if err != nil {
		return nil, err
	}
	setSessionCookie(c, secret, int(browserTTL.Seconds()))
	return obj{"accepted": true}, nil
}

func invalidateLogins(c *request, tx *sql.Tx, user, keep string) error {
	if _, err := tx.ExecContext(c.Context(), "DELETE FROM harness_pairings WHERE user_id=$1", user); err != nil {
		return err
	}
	if _, err := tx.ExecContext(c.Context(), "DELETE FROM harness_access WHERE user_id=$1 AND secret_hash<>$2", user, keep); err != nil {
		return err
	}
	_, err := tx.ExecContext(c.Context(), "DELETE FROM harness_agent_tokens WHERE user_id=$1", user)
	return err
}
