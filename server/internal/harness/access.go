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
	s.route("GET /access/identity", bearerOnly, func(c *request) (any, error) { return c.user, nil })
	s.route("GET /access/status", public, func(c *request) (any, error) {
		result := obj{"authenticated": false, "mainbotOnline": false, "insecure": requestScheme(c.Request) != "https"}
		user, err := s.requestUser(c, business)
		if errors.Is(err, sql.ErrNoRows) {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		online, err := s.mainbotOnline(c.Context(), user.ID)
		if err != nil {
			return nil, err
		}
		if user.OriginDevice != "" {
			result["originDeviceId"] = user.OriginDevice
		}
		result["user"] = user
		result["authenticated"] = true
		result["mainbotOnline"] = online
		return result, nil
	})
	s.route("POST /access/exchange", public, func(c *request) (any, error) {
		var body struct{ Ticket string }
		if err := c.body(&body); err != nil {
			return nil, err
		}
		return s.exchange(c, body.Ticket)
	})
	s.route("GET /access/sessions", browserOnly, func(c *request) (any, error) {
		rows, err := s.db.QueryContext(c.Context(), `SELECT secret_hash,expires_at FROM harness_access WHERE user_id=$1 AND kind='browser' AND expires_at>$2 ORDER BY expires_at DESC`, c.id(), now())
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
	s.route("POST /access/sessions/link", business, func(c *request) (any, error) {
		if c.bearer != "" {
			return s.ticket(c, store.Hash(c.bearer))
		}
		var hash sql.NullString
		if err := s.db.QueryRowContext(c.Context(), "SELECT credential_hash FROM harness_access WHERE secret_hash=$1 AND user_id=$2", store.Hash(c.cookie), c.id()).Scan(&hash); err != nil {
			return nil, err
		}
		return s.ticket(c, hash)
	})
	s.route("DELETE /access/sessions/{id}", browserOnly, func(c *request) (any, error) {
		id := c.PathValue("id")
		_, err := s.db.ExecContext(c.Context(), "DELETE FROM harness_access WHERE secret_hash=$1 AND user_id=$2 AND kind='browser'", id, c.id())
		if err == nil && id == store.Hash(c.cookie) {
			setSessionCookie(c, "", -1)
		}
		return obj{"revoked": true}, err
	})
}

func consoleHeader(c *request) error {
	if c.Header.Get("X-JAgent-Console") != "1" {
		return fail(403, "CSRF", "Open the Console to sign in")
	}
	return nil
}
func setSessionCookie(c *request, value string, age int) {
	http.SetCookie(c.w, &http.Cookie{Name: "jagent_session", Path: "/", Value: value, HttpOnly: true, Secure: requestScheme(c.Request) == "https", SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func (s *Server) ticket(c *request, hash any) (any, error) {
	ticket := store.Secret("jht_")
	expires := time.Now().Add(time.Minute).UnixMilli()
	_, err := s.db.ExecContext(c.Context(), "INSERT INTO harness_access(secret_hash,kind,user_id,credential_hash,expires_at) VALUES($1,'ticket',$2,$3,$4)", store.Hash(ticket), c.id(), hash, expires)
	return obj{"ticket": ticket, "expiresAt": expires}, err
}
func (s *Server) exchange(c *request, ticket string) (any, error) {
	if err := consoleHeader(c); err != nil {
		return nil, err
	}
	old, err := store.ByCookie(c.Context(), s.db, c.cookie)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	secret := store.Secret("jhs_")
	err = store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		var owner string
		var credential sql.NullString
		err := tx.QueryRowContext(c.Context(), `DELETE FROM harness_access WHERE secret_hash=$1 AND kind='ticket' AND expires_at>$2 AND EXISTS(SELECT 1 FROM harness_users u WHERE u.id=harness_access.user_id AND u.active AND (harness_access.credential_hash IS NULL OR u.token_hash=harness_access.credential_hash)) RETURNING user_id,credential_hash`, store.Hash(ticket), now()).Scan(&owner, &credential)
		if errors.Is(err, sql.ErrNoRows) {
			return denied()
		}
		if err != nil {
			return err
		}
		if old.ID != "" && old.ID != owner {
			return fail(409, "DIFFERENT_USER", "Use a separate browser profile for another user")
		}
		_, err = tx.ExecContext(c.Context(), "INSERT INTO harness_access(secret_hash,kind,user_id,credential_hash,expires_at) VALUES($1,'browser',$2,$3,$4)", store.Hash(secret), owner, credential, time.Now().Add(browserTTL).UnixMilli())
		return err
	})
	if err != nil {
		return nil, err
	}
	setSessionCookie(c, secret, int(browserTTL.Seconds()))
	return obj{"accepted": true}, nil
}
