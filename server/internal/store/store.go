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
	// Concurrent first starts can race while creating the schema or its
	// catalogs. Retry the rolled-back DDL, without a session lock.
	for attempt := 0; ; attempt++ {
		err = Transaction(ctx, db, func(tx *sql.Tx) error {
			if driver == "postgres" && namespace != "" {
				if _, err := tx.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+namespace); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, schema)
			return err
		})
		var conflict *pq.Error
		if attempt >= 2 || !errors.As(err, &conflict) || (conflict.Code != "23505" && conflict.Code != "42P06" && conflict.Code != "42P07" && conflict.Code != "42710") {
			break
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
