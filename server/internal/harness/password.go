package harness

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
	"golang.org/x/crypto/argon2"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,47}$`)

func username(raw string, local bool) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if !usernamePattern.MatchString(name) || strings.HasPrefix(name, "user_") || name == "local" && !local {
		return "", invalid("Choose a unique username of 3–48 letters, numbers, dots, hyphens or underscores")
	}
	return name, nil
}

// Bound memory-heavy password verification locally. Count attempts across
// replicas in the same transaction, rolling back both counters on denial.
type passwordGuard struct {
	active atomic.Int32
	proxy  netip.Addr
}

// Only an explicitly trusted direct peer can supply the client address.
func (g *passwordGuard) clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if g.proxy.IsValid() && host == g.proxy.String() {
		if values := r.Header.Values("X-Real-IP"); len(values) == 1 {
			if ip, err := netip.ParseAddr(values[0]); err == nil && ip.Zone() == "" {
				return ip.Unmap().String()
			}
		}
	}
	return host
}

func (s *Server) acquirePassword(ctx context.Context, host, name string) error {
	if s.passwords.active.Add(1) > 4 {
		s.passwords.release()
		return tooManyPasswords()
	}
	err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		at := now()
		for _, item := range []struct {
			subject string
			limit   int
		}{{"ip:" + host, 60}, {"user:" + name, 10}} {
			result, err := tx.ExecContext(ctx, `INSERT INTO harness_login_attempts(subject,expires,attempts) VALUES($1,$2,1)
 ON CONFLICT(subject) DO UPDATE SET
 attempts=CASE WHEN harness_login_attempts.expires<=$3 THEN 1 ELSE harness_login_attempts.attempts+1 END,
 expires=CASE WHEN harness_login_attempts.expires<=$3 THEN excluded.expires ELSE harness_login_attempts.expires END
 WHERE harness_login_attempts.expires<=$3 OR harness_login_attempts.attempts<$4`, store.Hash(item.subject), at+time.Minute.Milliseconds(), at, item.limit)
			if err != nil {
				return err
			}
			if n, _ := result.RowsAffected(); n == 0 {
				return tooManyPasswords()
			}
		}
		return nil
	})
	if err != nil {
		s.passwords.release()
	}
	return err
}
func (g *passwordGuard) release() { g.active.Add(-1) }

func tooManyPasswords() error {
	return fail(429, "LOGIN_BUSY", "Too many attempts. Please try again in a minute.")
}

func derive(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}

func hashPassword(password string) string {
	var salt [16]byte
	rand.Read(salt[:])
	return base64.RawStdEncoding.EncodeToString(append(salt[:], derive(password, salt[:])...))
}

func passwordMatches(password, hash string) bool {
	raw, err := base64.RawStdEncoding.DecodeString(hash)
	valid := err == nil && len(raw) == 48
	// Do the same work for unknown and passwordless accounts.
	if !valid {
		raw = make([]byte, 48)
	}
	return subtle.ConstantTimeCompare(derive(password, raw[:16]), raw[16:]) == 1 && valid
}

func validatePassword(password string) error {
	if n := utf8.RuneCountInString(password); n < 15 || n > 256 {
		return invalid("Use 15–256 characters for the password")
	}
	return nil
}

func (s *Server) registerAccount(c *request) (any, error) {
	if !s.registrationEnabled {
		return nil, fail(403, "REGISTRATION_DISABLED", "Registration is disabled on this Harness")
	}
	var b struct{ Username, Password string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	name, err := username(b.Username, false)
	if err != nil {
		return nil, err
	}
	if err := validatePassword(b.Password); err != nil {
		return nil, err
	}
	if err := s.acquirePassword(c.Context(), s.passwords.clientIP(c.Request), name); err != nil {
		return nil, err
	}
	defer s.passwords.release()
	hash := hashPassword(b.Password)
	return s.startSession(c, func(tx *sql.Tx) (string, bool, error) {
		u, err := insertUser(c.Context(), tx, name, name, hash)
		return u.ID, false, err
	})
}

func (s *Server) login(c *request) (any, error) {
	var b struct{ Username, Password string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	name := strings.ToLower(strings.TrimSpace(b.Username))
	if !usernamePattern.MatchString(name) || len(b.Password) > 1024 {
		return nil, denied()
	}
	if err := s.acquirePassword(c.Context(), s.passwords.clientIP(c.Request), name); err != nil {
		return nil, err
	}
	defer s.passwords.release()
	var id, hash string
	err := s.db.QueryRowContext(c.Context(), "SELECT id,password_hash FROM harness_users WHERE username=$1 AND active AND password_hash IS NOT NULL", name).Scan(&id, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if !passwordMatches(b.Password, hash) {
		return nil, fail(401, "INVALID_LOGIN", "Incorrect username or password")
	}
	return s.startSession(c, func(tx *sql.Tx) (string, bool, error) {
		// Recheck the hash and lock the row until the session is inserted.
		// A concurrent password reset must invalidate this login too.
		err := tx.QueryRowContext(c.Context(), "UPDATE harness_users SET password_hash=password_hash WHERE id=$1 AND active AND password_hash=$2 RETURNING id", id, hash).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			err = denied()
		}
		return id, false, err
	})
}

func (s *Server) updatePassword(c *request) (any, error) {
	var b struct{ Username, CurrentPassword, Password string }
	if err := c.body(&b); err != nil {
		return nil, err
	}
	setup := strings.HasSuffix(c.URL.Path, "/setup")
	if setup && !c.user.CanSetup {
		return nil, fail(403, "SETUP_REQUIRED", "Use a server-approved sign-in to set your first password")
	}
	name := c.user.Username
	if setup && name == "" {
		var err error
		name, err = username(b.Username, c.id() == "local")
		if err != nil {
			return nil, err
		}
	}
	if err := validatePassword(b.Password); err != nil {
		return nil, err
	}
	if err := s.acquirePassword(c.Context(), s.passwords.clientIP(c.Request), name); err != nil {
		return nil, err
	}
	defer s.passwords.release()
	var previous string
	if !setup {
		if !c.user.HasPassword {
			return nil, denied()
		}
		if err := s.db.QueryRowContext(c.Context(), "SELECT COALESCE(password_hash,'') FROM harness_users WHERE id=$1", c.id()).Scan(&previous); err != nil {
			return nil, err
		}
		if !passwordMatches(b.CurrentPassword, previous) {
			return nil, fail(401, "PASSWORD", "Current password is incorrect")
		}
	}
	hash := hashPassword(b.Password)
	session := store.Hash(c.cookie)
	err := store.Transaction(c.Context(), s.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(c.Context(), `UPDATE harness_users SET username=$1,password_hash=$2 WHERE id=$3 AND active
            AND COALESCE(password_hash,'')=$4 AND EXISTS(SELECT 1 FROM harness_access WHERE secret_hash=$5 AND user_id=$3 AND expires_at>$6 AND (can_setup OR NOT $7))
            AND NOT EXISTS(SELECT 1 FROM harness_users WHERE username=$1 AND id<>$3)`, name, hash, c.id(), previous, session, now(), setup)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return fail(409, "ACCOUNT_CHANGED", "Username unavailable or account changed")
		}
		return invalidateLogins(c, tx, c.id(), session)
	})
	return obj{"updated": true}, err
}
