package harness

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestEvolutionLearnsQuotaWindows(t *testing.T) {
	ctx := t.Context()
	address := "sqlite:" + filepath.Join(t.TempDir(), "quota.db")
	open := func() *sql.DB {
		t.Helper()
		db, err := store.Open(ctx, address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open()
	epoch := time.Now().UnixMilli()
	fail := func(id string, minute int64, hint, want time.Duration) {
		t.Helper()
		at := epoch + minute*time.Minute.Milliseconds()
		var retry int64
		err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
			var err error
			retry, err = quotaRetryAt(ctx, tx, id, at, hint)
			return err
		})
		if err != nil || retry-at != want.Milliseconds() {
			t.Fatalf("minute %d: retry in %d ms, want %s: %v", minute, retry-at, want, err)
		}
	}
	// Access was denied at 0, 1 and 3 minutes, then returned by minute 7.
	fail("a", 0, 0, time.Minute)
	fail("a", 1, 0, 2*time.Minute)
	fail("a", 3, 0, 4*time.Minute)
	db.Close()
	db = open()
	if err := store.Transaction(ctx, db, func(tx *sql.Tx) error {
		return recordQuotaRecovery(ctx, tx, "a", epoch+7*time.Minute.Milliseconds())
	}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = open()
	fail("a", 10, 0, 5*time.Minute)
	fail("b", 10, 0, time.Minute)
	fail("a", 15, 0, time.Minute)
	fail("a", 16, 0, 2*time.Minute)
	fail("a", 18, 2*time.Hour, 2*time.Hour)
	fail("b", 130, 0, time.Hour)
}
