package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
)

func TestCLIUsesRunningServerFromAnyDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("JAGENT_ADMIN_TOKEN_FILE", "")
	t.Setenv("JAGENT_DATASOURCE_URL", "")
	t.Chdir(t.TempDir())
	var token string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/admin/status" || r.Header.Get("Authorization") != "Admin "+token {
			t.Error("unexpected CLI request")
			http.Error(w, "denied", 401)
			return
		}
		fmt.Fprint(w, `{"pid":123}`)
	}))
	defer server.Close()
	address, _ := url.Parse(server.URL)
	path, err := adminPath("", address.Port())
	if err != nil {
		t.Fatal(err)
	}
	token, err = adminCredential(path, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("JAGENT_SERVER_URL", server.URL)
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	os.Args = []string{"jagent-server", "status"}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	server.Close()
	if err := run(); err == nil {
		t.Fatal("status succeeded with the Harness stopped")
	}
	if _, err := os.Stat("jagent-go.db"); !os.IsNotExist(err) {
		t.Fatal("CLI opened a local database")
	}
	if _, err := newOperator("http://remote.example", path); err == nil {
		t.Fatal("accepted unencrypted remote administration")
	}
	if _, err := newOperator("https://remote.example", ""); err == nil {
		t.Fatal("accepted implicit local credential for remote host")
	}
}
