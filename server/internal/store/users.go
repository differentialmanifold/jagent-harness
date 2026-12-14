package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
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
	OriginDevice string `json:"-"`
	ID           string `json:"userId"`
	Name         string `json:"name"`
	Active       bool   `json:"active"`
	Created      int64  `json:"createdAt"`
}

func ByToken(ctx context.Context, db *sql.DB, token string) (User, error) {
	var u User
	err := db.QueryRowContext(ctx, "SELECT id,name,active,created_at FROM harness_users WHERE token_hash=$1 AND active", Hash(token)).Scan(&u.ID, &u.Name, &u.Active, &u.Created)
	return u, err
}

func ByCookie(ctx context.Context, db *sql.DB, cookie string) (User, error) {
	var u User
	err := db.QueryRowContext(ctx, `SELECT u.id,u.name,u.active,u.created_at,COALESCE(d.id,'') FROM harness_users u JOIN harness_access a ON a.user_id=u.id
        LEFT JOIN harness_devices d ON d.owner=u.id AND d.id=a.device_id AND d.revoked_at=0
        WHERE a.secret_hash=$1 AND a.kind='browser' AND a.expires_at>$2 AND u.active AND (a.credential_hash IS NULL OR a.credential_hash=u.token_hash)`, Hash(cookie), time.Now().UnixMilli()).Scan(&u.ID, &u.Name, &u.Active, &u.Created, &u.OriginDevice)
	return u, err
}

func SaveCredential(ctx context.Context, db *sql.DB, id, name, path string, create bool) error {
	token := Secret("jhu_")
	return issuePrivate(ctx, db, path, "# JAgentHarness user: "+id+"\nJAGENT_USER_TOKEN="+token+"\n", func(tx *sql.Tx) error {
		if create {
			_, err := tx.ExecContext(ctx, "INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES($1,$2,true,$3,$4)", id, name, Hash(token), time.Now().UnixMilli())
			return err
		}
		res, err := tx.ExecContext(ctx, "UPDATE harness_users SET active=true,token_hash=$1 WHERE id=$2", Hash(token), id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return sql.ErrNoRows
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM harness_access WHERE user_id=$1", id)
		return err
	})
}
func SaveTicket(ctx context.Context, db *sql.DB, id, origin, path string) error {
	raw := Secret("jht_")
	return issuePrivate(ctx, db, path, origin+"/#jagent-ticket="+raw+"\n", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "INSERT INTO harness_access(secret_hash,kind,user_id,expires_at) SELECT $1,'ticket',id,$2 FROM harness_users WHERE id=$3 AND active", Hash(raw), time.Now().Add(time.Minute).UnixMilli(), id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if n == 0 && err == nil {
			return sql.ErrNoRows
		}
		return err
	})
}

func backupCredential(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// Keep the existing credential valid when publishing its replacement fails.
func issuePrivate(ctx context.Context, db *sql.DB, path, content string, issue func(*sql.Tx) error) error {
	if path == "" {
		return errors.New("a credential output path is required")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".jagent-credential-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	next := filepath.Join(stage, "next")
	if err := os.WriteFile(next, []byte(content), 0600); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := issue(tx); err != nil {
		return err
	}
	previous := filepath.Join(stage, "previous")
	exists := false
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("credential output must be a regular file")
		}
		if err := backupCredential(path, previous); err != nil {
			return err
		}
		exists = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(next, path); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		var restore error
		if exists {
			restore = os.Rename(previous, path)
		} else {
			restore = os.Remove(path)
		}
		return errors.Join(err, restore)
	}
	return nil
}

func Bootstrap(ctx context.Context, db *sql.DB, path string) error {
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_users WHERE id='local')").Scan(&exists); err != nil || exists {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return errors.New("new database requires a fresh local credential file")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return SaveCredential(ctx, db, "local", "Local user", path, true)
}
