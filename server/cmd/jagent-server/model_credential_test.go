package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
)

func TestProviderCredentialConfig(t *testing.T) {
	t.Setenv("JAGENT_OPENAI_BASE_URL", "http://127.0.0.1:1234/v1")
	t.Setenv("JAGENT_OPENAI_API_KEY", "static-test-key")
	t.Setenv("JAGENT_MODEL_AUTH_EXEC", "")
	client, err := providerConfig()
	if err != nil || client.Config.UseExecCredential || client.Config.Key != "static-test-key" {
		t.Fatalf("expected static credentials by default: %v", err)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("JAGENT_MODEL_AUTH_EXEC", path)
	t.Setenv("JAGENT_MODEL_AUTH_EXEC_ARGS", `["--state","a file.json"]`)
	t.Setenv("JAGENT_MODEL_AUTH_EXEC_TIMEOUT", "0")
	client, err = providerConfig()
	if err != nil || !client.Config.UseExecCredential || client.ExecAuth == nil || client.Config.Key != "" {
		t.Fatalf("expected exec source without static fallback: %v", err)
	}
	t.Setenv("JAGENT_MODEL_AUTH_EXEC_ARGS", `[null]`)
	if _, err := providerConfig(); err == nil {
		t.Fatal("invalid plugin args accepted")
	}
	t.Setenv("JAGENT_MODEL_AUTH_EXEC_ARGS", "")
	t.Setenv("JAGENT_MODEL_AUTH_EXEC_TIMEOUT", "-1s")
	if _, err := providerConfig(); err == nil {
		t.Fatal("negative plugin timeout accepted")
	}
}

func TestModelCredentialPath(t *testing.T) {
	name := "jagent-model-auth"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("lookup fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(first)
	t.Setenv("JAGENT_MODEL_AUTH_EXEC", "")
	if err := os.Unsetenv("JAGENT_MODEL_AUTH_EXEC"); err != nil {
		t.Fatal(err)
	}
	cfg := model.Config{BaseURL: "https://model.example/v1"}
	check := func(want string) {
		t.Helper()
		got, err := modelCredentialPath(cfg)
		if err != nil || got != want {
			t.Fatalf("got (%q, %v), want %q", got, err, want)
		}
	}
	t.Setenv("PATH", ".")
	check("")
	t.Setenv("PATH", strings.Join([]string{".", second, first}, string(os.PathListSeparator)))
	check(filepath.Join(second, name))
	cfg.Key = "static-test-key"
	check("")
	t.Setenv("JAGENT_MODEL_AUTH_EXEC", filepath.Join(first, name))
	check(filepath.Join(first, name))
	for _, invalid := range []string{name, filepath.Join(first, "missing")} {
		t.Setenv("JAGENT_MODEL_AUTH_EXEC", invalid)
		if _, err := modelCredentialPath(cfg); err == nil {
			t.Fatalf("invalid explicit path %q should fail", invalid)
		}
	}
	cfg.Key = ""
	t.Setenv("JAGENT_MODEL_AUTH_EXEC", "")
	check("")
}

func TestOutputTokenLimit(t *testing.T) {
	t.Setenv("JAGENT_MODEL_AUTH_EXEC", "")
	t.Setenv("JAGENT_CONTEXT_WINDOW_TOKENS", "4096")
	for _, raw := range []string{"", "1024", "0", "-1", "invalid", "4096"} {
		t.Setenv("JAGENT_MODEL_MAX_COMPLETION_TOKENS", raw)
		c, err := providerConfig()
		switch raw {
		case "":
			if err != nil || c.Config.MaxCompletionTokens != 0 {
				t.Fatal(raw, err)
			}
		case "1024":
			if err != nil || c.Config.AvailableInputTokens() != 3072 {
				t.Fatal(raw, err)
			}
		default:
			if err == nil {
				t.Fatalf("accepted output limit %s", raw)
			}
		}
	}
}
