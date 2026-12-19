// Package store owns the SQL schema used by the Go Harness.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/lib/pq"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

func Open(ctx context.Context, address string) (*sql.DB, error) {
	driver := "sqlite"
	namespace := ""
	if id := os.Getenv("JAGENT_APPLICATION_ID"); id != "" && id != "agent-server" {
		sum := sha256.Sum256([]byte(id))
		namespace = fmt.Sprintf("jagent_%x", sum[:12])
	}
	pool := 5
	if v := os.Getenv("JAGENT_DATASOURCE_MAX_POOL_SIZE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, errors.New("invalid JAGENT_DATASOURCE_MAX_POOL_SIZE")
		}
		pool = n
	}
	switch {
	case strings.HasPrefix(address, "postgres://"), strings.HasPrefix(address, "postgresql://"):
		driver = "postgres"
		u, err := url.Parse(address)
		if err != nil {
			return nil, errors.New("invalid PostgreSQL connection URL")
		}
		if name := os.Getenv("JAGENT_DATASOURCE_USERNAME"); name != "" {
			u.User = url.UserPassword(name, os.Getenv("JAGENT_DATASOURCE_PASSWORD"))
		}
		if namespace != "" {
			q := u.Query()
			q.Set("search_path", namespace)
			u.RawQuery = q.Encode()
		}
		address = u.String()
	case strings.HasPrefix(address, "sqlite:"):
		address = strings.TrimPrefix(address, "sqlite:")
		if namespace != "" && address != ":memory:" {
			path, query, ok := strings.Cut(address, "?")
			address = path + "." + namespace
			if ok {
				address += "?" + query
			}
		}
		if address == "" {
			return nil, errors.New("missing SQLite database path")
		}
	default:
		return nil, errors.New("expected sqlite: or postgresql: database URL")
	}
	db, err := sql.Open(driver, address)
	if err != nil {
		return nil, err
	}
	if driver == "sqlite" {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(pool)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err == nil {
		if driver == "postgres" {
			// Serialize concurrent cold starts, including CREATE SCHEMA.
			_, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext('jagent-schema'))")
		}
		if err == nil && driver == "postgres" && namespace != "" {
			_, err = tx.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+namespace)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, schema)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize %s database: %w", driver, err)
	}
	return db, nil
}

func Transaction(ctx context.Context, db *sql.DB, run func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ReserveWorker pins a single PostgreSQL connection for the life of the
// replica. Concurrent processes using the same recovery slot must fail closed.
func ReserveWorker(ctx context.Context, db *sql.DB, id string) (*sql.Conn, error) {
	if _, ok := db.Driver().(*pq.Driver); !ok {
		return nil, nil
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var held bool
	err = conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtext(current_schema()),hashtext($1))", id).Scan(&held)
	if err != nil || !held {
		conn.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("JAGENT_INSTANCE_ID %q already running in this schema", id)
	}
	db.SetMaxOpenConns(db.Stats().MaxOpenConnections + 1)
	return conn, nil
}
