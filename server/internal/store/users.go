package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func Secret(prefix string) string {
	var b [32]byte
	rand.Read(b[:])
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}
func Hash(s string) string {
	d := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(d[:])
}

type User struct {
	Username     string `json:"username,omitempty"`
	HasPassword  bool   `json:"hasPassword"`
	CanSetup     bool   `json:"canSetup,omitempty"`
	OriginDevice string `json:"-"`
	ID           string `json:"userId"`
	Name         string `json:"name"`
	Active       bool   `json:"active"`
	Created      int64  `json:"createdAt"`
}

const userFields = `u.id,u.name,u.active,u.created_at,COALESCE(u.username,''),u.password_hash IS NOT NULL`

func readUser(row *sql.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.Active, &u.Created, &u.Username, &u.HasPassword)
	return u, err
}

func ByToken(ctx context.Context, db *sql.DB, token string) (User, error) {
	return readUser(db.QueryRowContext(ctx, "SELECT "+userFields+" FROM harness_users u WHERE token_hash=$1 AND active", Hash(token)))
}

func ByAgentToken(ctx context.Context, db *sql.DB, token string) (User, error) {
	return readUser(db.QueryRowContext(ctx, `SELECT `+userFields+` FROM harness_agent_tokens t
		JOIN harness_users u ON u.id=t.user_id WHERE t.secret_hash=$1 AND u.active`, Hash(token)))
}

// The built-in local ID remains usable after the account chooses a username.
func ByAccount(ctx context.Context, db *sql.DB, account string) (User, error) {
	return readUser(db.QueryRowContext(ctx, "SELECT "+userFields+" FROM harness_users u WHERE id=$1 OR username=$2", account, strings.ToLower(account)))
}

func ByCookie(ctx context.Context, db *sql.DB, cookie string) (User, error) {
	var u User
	err := db.QueryRowContext(ctx, `SELECT `+userFields+`,a.can_setup AND u.password_hash IS NULL,COALESCE(d.id,'')
        FROM harness_users u JOIN harness_access a ON a.user_id=u.id
        LEFT JOIN harness_devices d ON d.owner=u.id AND d.id=a.device_id AND d.revoked_at=0
        WHERE a.secret_hash=$1 AND a.expires_at>$2 AND u.active`, Hash(cookie), time.Now().UnixMilli()).Scan(
		&u.ID, &u.Name, &u.Active, &u.Created, &u.Username, &u.HasPassword, &u.CanSetup, &u.OriginDevice)
	return u, err
}

// Bootstrap creates the built-in account once. Its private bearer is for
// local automation, independent of browser sessions and operator access.
func Bootstrap(ctx context.Context, db *sql.DB, path string) error {
	return Transaction(ctx, db, func(tx *sql.Tx) error {
		// Serialize creation of the one local account and its credential file.
		if _, err := tx.ExecContext(ctx, "UPDATE harness_cluster SET id=id WHERE id=1"); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_users WHERE id='local')").Scan(&exists); err != nil || exists {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			return errors.New("new database requires a fresh local credential file")
		}
		if err != nil {
			return err
		}
		token := Secret("jhu_")
		_, err = file.WriteString("JAGENT_USER_TOKEN=" + token + "\n")
		if err = errors.Join(err, file.Close()); err == nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('local','Local user',true,$1,$2)", Hash(token), time.Now().UnixMilli())
		}
		if err != nil {
			return errors.Join(err, os.Remove(path))
		}
		return nil
	})
}
