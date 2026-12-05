package main

import (
	"os"
	"testing"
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
