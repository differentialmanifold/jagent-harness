package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialResetPublishesBeforeRevocation(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	dir := t.TempDir()
	out := filepath.Join(dir, "user.env")
	if err := SaveCredential(ctx, db, "user", "Test User", out, true); err != nil {
		t.Fatal(err)
	}
	readToken := func() string {
		t.Helper()
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		_, token, found := strings.Cut(string(data), "JAGENT_USER_TOKEN=")
		if !found {
			t.Fatal("credential file is missing token")
		}
		return strings.TrimSpace(token)
	}
	first := readToken()
	if err := SaveCredential(ctx, db, "user", "", dir, false); err == nil {
		t.Fatal("credential reset accepted a directory as output")
	}
	if _, err := ByToken(ctx, db, first); err != nil {
		t.Fatalf("failed reset revoked the current credential: %v", err)
	}
	if err := SaveCredential(ctx, db, "user", "", out, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ByToken(ctx, db, first); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old token after rotation: %v", err)
	}
	if _, err := ByToken(ctx, db, readToken()); err != nil {
		t.Fatalf("new credential is invalid: %v", err)
	}
}
