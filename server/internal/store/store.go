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

	_ "github.com/lib/pq"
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
		if driver == "postgres" && namespace != "" {
			_, err = tx.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+namespace)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, schema)
		}
		if err == nil {
			err = migrate(ctx, tx, driver)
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

// migrate upgrades tables created by earlier releases. CREATE TABLE IF NOT
// EXISTS leaves the shape of an existing table untouched, so columns added to
// a released table need an explicit step here.
func migrate(ctx context.Context, tx *sql.Tx, driver string) error {
	// The wiki release added per-resource sequence numbers to harness_changes.
	column := `SELECT EXISTS(SELECT 1 FROM pragma_table_info('harness_changes') WHERE name='resource')`
	if driver == "postgres" {
		column = `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='harness_changes' AND column_name='resource')`
	}
	var present bool
	if err := tx.QueryRowContext(ctx, column).Scan(&present); err != nil || present {
		return err
	}
	for _, q := range []string{
		`ALTER TABLE harness_changes ADD COLUMN resource TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE harness_changes ADD COLUMN sequence BIGINT NOT NULL DEFAULT 0`,
		`UPDATE harness_changes SET sequence=(SELECT COUNT(*) FROM harness_changes older WHERE older.owner=harness_changes.owner AND older.resource=harness_changes.resource AND older.id<=harness_changes.id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS harness_changes_resource ON harness_changes(owner,resource,sequence)`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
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
