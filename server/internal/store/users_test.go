package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapKeepsTheLocalCredential(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, "sqlite::memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	dir := t.TempDir()
	out := filepath.Join(dir, "user.env")
	if err := Bootstrap(ctx, db, out); err != nil {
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
	if err := Bootstrap(ctx, db, out); err != nil || first != readToken() {
		t.Fatalf("startup replaced existing credentials: %v", err)
	}
	if user, err := ByToken(ctx, db, first); err != nil || user.ID != "local" {
		t.Fatalf("invalid local credential: %v", err)
	}
	if _, err := db.Exec("DELETE FROM harness_users"); err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(ctx, db, out); err == nil || first != readToken() {
		t.Fatal("new database should not overwrite another server's credential")
	}
}
