package harness

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

const browserTTL = 30 * 24 * time.Hour

func (s *Server) accessRoutes() {
	s.route("GET /access/identity", bearerOnly, func(c *request) (any, error) { return c.user, nil })
	s.route("GET /access/status", public, func(c *request) (any, error) {
		result := obj{"authenticated": false, "mainbotOnline": false, "insecure": requestScheme(c.Request) != "https"}
		var user store.User
		var err error
		switch {
		case c.cookie != "":
			user, err = store.ByCookie(c.Context(), s.db, c.cookie)
		case c.bearer != "":
			user, err = store.ByToken(c.Context(), s.db, c.bearer)
		default:
			return result, nil
		}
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
		result["user"] = user
		result["authenticated"] = true
		result["mainbotOnline"] = online
		return result, nil
	})
	s.route("POST /access/browser", bearerOnly, func(c *request) (any, error) {
		id := c.Header.Get("X-Runner-Id")
		if err := s.runnerAuth(c, id); err != nil {
			return nil, err
		}
		return s.ticket(c, store.Hash(c.bearer))
	})
	s.route("POST /access/exchange", public, func(c *request) (any, error) {
		var body struct{ Ticket string }
		if err := c.body(&body); err != nil {
			return nil, err
		}
		return s.exchange(c, body.Ticket)
	})
	s.route("GET /access/devices", browserOnly, func(c *request) (any, error) {
		rows, err := s.db.QueryContext(c.Context(), `SELECT secret_hash,expires_at FROM harness_access WHERE user_id=$1 AND kind='browser' AND expires_at>$2 ORDER BY expires_at DESC`, c.id(), now())
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		devices := []obj{}
		for rows.Next() {
			var id string
			var expires int64
			if err := rows.Scan(&id, &expires); err != nil {
				return nil, err
			}
			devices = append(devices, obj{"id": id, "expiresAt": expires, "current": id == store.Hash(c.cookie)})
		}
		return devices, rows.Err()
	})
	s.route("POST /access/devices/link", browserOnly, func(c *request) (any, error) {
		var hash sql.NullString
		if err := s.db.QueryRowContext(c.Context(), "SELECT credential_hash FROM harness_access WHERE secret_hash=$1 AND user_id=$2", store.Hash(c.cookie), c.id()).Scan(&hash); err != nil {
			return nil, err
		}
		return s.ticket(c, hash)
	})
	s.route("DELETE /access/devices/{id}", browserOnly, func(c *request) (any, error) {
		id := c.PathValue("id")
		_, err := s.db.ExecContext(c.Context(), "DELETE FROM harness_access WHERE secret_hash=$1 AND user_id=$2 AND kind='browser'", id, c.id())
		if err == nil && id == store.Hash(c.cookie) {
			setSessionCookie(c, "", -1)
		}
		return obj{"revoked": true}, err
	})
	s.route("POST /access/pair/start", public, s.startPair)
	s.route("POST /access/pair/info", bearerOnly, s.approvePair)
	s.route("POST /access/pair/approve", bearerOnly, s.approvePair)
	s.route("POST /access/pair/poll", public, func(c *request) (any, error) {
		if err := consoleHeader(c); err != nil {
			return nil, err
		}
		var body struct{ Claim string }
		if err := c.body(&body); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(body.Claim, "jhp_") || len(body.Claim) != 47 {
			return nil, pairExpired()
		}
		var exists bool
		err := s.db.QueryRowContext(c.Context(), "SELECT EXISTS(SELECT 1 FROM harness_pairs WHERE claim_hash=$1 AND expires_at>$2)", store.Hash(body.Claim), now()).Scan(&exists)
		if err != nil {
			return nil, err
		}
		if exists {
			return obj{"accepted": false}, nil
		}
		result, err := s.exchange(c, body.Claim)
		var p *problem
		if errors.As(err, &p) && p.Status == 401 {
			return nil, pairExpired()
		}
		return result, err
	})
}
func consoleHeader(c *request) error {
	if c.Header.Get("X-JAgent-Console") != "1" {
		return fail(403, "CSRF", "Open the Console to sign in")
	}
	return nil
}
func pairExpired() error { return fail(410, "PAIR_EXPIRED", "Pairing code expired or already used") }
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
func (s *Server) startPair(c *request) (any, error) {
	if err := consoleHeader(c); err != nil {
		return nil, err
	}
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var random [8]byte
	rand.Read(random[:])
	for i, n := range random {
		random[i] = alphabet[int(n)%len(alphabet)]
	}
	code := string(random[:])
	claim := store.Secret("jhp_")
	expires := time.Now().Add(5 * time.Minute).UnixMilli()
	browser := "Browser"
	for _, b := range []string{"Edg", "Firefox", "Chrome", "Safari"} {
		if strings.Contains(c.UserAgent(), b+"/") {
			browser = b
			if b == "Edg" {
				browser = "Edge"
			}
			break
		}
	}
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(c.Context(), "DELETE FROM harness_pairs WHERE expires_at<=$1", now()); err != nil {
			return err
		}
		res, err := tx.ExecContext(c.Context(), `INSERT INTO harness_pairs(code,claim_hash,browser,expires_at) SELECT $1,$2,$3,$4 WHERE (SELECT COUNT(*) FROM harness_pairs)<128 ON CONFLICT DO NOTHING`, code, store.Hash(claim), browser, expires)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if n == 0 {
			return fail(429, "PAIR_BUSY", "Try pairing again in a few minutes")
		}
		return err
	})
	return obj{"code": code[:4] + "-" + code[4:], "claim": claim, "expiresAt": expires}, err
}
func (s *Server) approvePair(c *request) (any, error) {
	if err := s.runnerAuth(c, c.Header.Get("X-Runner-Id")); err != nil {
		return nil, err
	}
	var body struct{ Code string }
	if err := c.body(&body); err != nil {
		return nil, err
	}
	code := strings.ToUpper(strings.ReplaceAll(body.Code, "-", ""))
	var browser string
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		var claim string
		var expires int64
		query := "SELECT browser,claim_hash,expires_at FROM harness_pairs WHERE code=$1 AND expires_at>$2"
		approve := strings.HasSuffix(c.URL.Path, "/approve")
		if approve {
			query = "DELETE FROM harness_pairs WHERE code=$1 AND expires_at>$2 RETURNING browser,claim_hash,expires_at"
		}
		err := tx.QueryRowContext(c.Context(), query, code, now()).Scan(&browser, &claim, &expires)
		if errors.Is(err, sql.ErrNoRows) {
			return pairExpired()
		}
		if err != nil || !approve {
			return err
		}
		_, err = tx.ExecContext(c.Context(), "INSERT INTO harness_access(secret_hash,kind,user_id,credential_hash,expires_at) VALUES ($1,'ticket',$2,$3,$4)", claim, c.id(), store.Hash(c.bearer), expires)
		return err
	})
	return obj{"browser": browser}, err
}
