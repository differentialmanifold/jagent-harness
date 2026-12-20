package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/harness"
	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/source"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func env(name, fallback string) string {
	if s := os.Getenv(name); s != "" {
		return s
	}
	return fallback
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(os.Args) > 1 {
		return runCLI(ctx, os.Args[1:])
	}
	db, err := store.Open(ctx, env("JAGENT_DATASOURCE_URL", "sqlite:jagent-go.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	archive, version, revision, digest, err := source.Read()
	if err != nil {
		return err
	}
	provider, err := providerConfig()
	if err != nil {
		return err
	}
	if err = store.Bootstrap(ctx, db, env("JAGENT_LOCAL_TOKEN_FILE", "data/go-user.env")); err != nil {
		return err
	}
	app, err := harness.New(ctx, db, provider, harness.Source{Archive: archive, Version: version, Revision: revision, Digest: digest})
	if err != nil {
		return err
	}
	defer func() { stop(); app.Wait() }()
	listener, err := net.Listen("tcp", net.JoinHostPort(env("AGENT_BIND_ADDRESS", "127.0.0.1"), env("AGENT_SERVER_PORT", "18181")))
	if err != nil {
		return err
	}
	defer listener.Close()
	path, err := adminPath(os.Getenv("JAGENT_ADMIN_TOKEN_FILE"), strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
	if err != nil {
		return err
	}
	secret, err := adminCredential(path, true)
	if err != nil {
		return err
	}
	app.SetAdminToken(secret)
	fmt.Println("Operator credential file:", path)
	srv := &http.Server{Handler: app, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	fmt.Println("Harness listening on", listener.Addr())
	exited := make(chan error, 1)
	go func() { exited <- srv.Serve(listener) }()
	select {
	case err = <-exited:
		stop()
	case <-app.Done():
		expired := ctx.Err() == nil
		stop()
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = srv.Shutdown(deadline)
		if err != nil {
			srv.Close()
		}
		if expired {
			return errors.New("Harness instance heartbeat expired")
		}
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func providerConfig() (model.Client, error) {
	cfg := model.Config{BaseURL: os.Getenv("JAGENT_OPENAI_BASE_URL"), Model: os.Getenv("JAGENT_MODEL"), Key: os.Getenv("JAGENT_OPENAI_API_KEY")}
	for _, setting := range []struct {
		name     string
		value    *bool
		fallback bool
	}{{"JAGENT_MODEL_STREAM_ENABLED", &cfg.Stream, true}, {"JAGENT_MODEL_INCLUDE_USAGE", &cfg.IncludeUsage, true}} {
		v, err := strconv.ParseBool(env(setting.name, strconv.FormatBool(setting.fallback)))
		if err != nil {
			return model.Client{}, fmt.Errorf("invalid %s", setting.name)
		}
		*setting.value = v
	}
	settings := map[string]int{"JAGENT_MODEL_TIMEOUT_SECONDS": 120, "JAGENT_MODEL_RETRY_MAX_ATTEMPTS": 3, "JAGENT_MODEL_RETRY_INITIAL_DELAY_MILLIS": 500, "JAGENT_MODEL_RETRY_MAX_DELAY_MILLIS": 3000, "JAGENT_CONTEXT_WINDOW_TOKENS": 128000}
	for k, def := range settings {
		v, err := strconv.Atoi(env(k, strconv.Itoa(def)))
		if err != nil || v < 1 {
			return model.Client{}, fmt.Errorf("invalid %s", k)
		}
		settings[k] = v
	}
	cfg.Attempts = settings["JAGENT_MODEL_RETRY_MAX_ATTEMPTS"]
	if strings.EqualFold(os.Getenv("JAGENT_MODEL_RETRY_ENABLED"), "false") {
		cfg.Attempts = 1
	}
	cfg.Window = settings["JAGENT_CONTEXT_WINDOW_TOKENS"]
	if raw := os.Getenv("JAGENT_MODEL_MAX_COMPLETION_TOKENS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n >= cfg.Window {
			return model.Client{}, errors.New("JAGENT_MODEL_MAX_COMPLETION_TOKENS must be positive and smaller than the context window")
		}
		cfg.MaxCompletionTokens = n
	}
	cfg.InitialDelay = time.Duration(settings["JAGENT_MODEL_RETRY_INITIAL_DELAY_MILLIS"]) * time.Millisecond
	cfg.MaxDelay = time.Duration(settings["JAGENT_MODEL_RETRY_MAX_DELAY_MILLIS"]) * time.Millisecond
	if v := os.Getenv("JAGENT_TEMPERATURE"); v != "" {
		t, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return model.Client{}, errors.New("invalid JAGENT_TEMPERATURE")
		}
		cfg.Temperature = &t
	}
	var source *model.ExecCredentialSource
	path, err := modelCredentialPath(cfg)
	if err != nil {
		return model.Client{}, err
	}
	if path != "" {
		var args []string
		if raw := os.Getenv("JAGENT_MODEL_AUTH_EXEC_ARGS"); raw != "" {
			var values []*string
			if err := json.Unmarshal([]byte(raw), &values); err != nil || values == nil {
				return model.Client{}, errors.New("JAGENT_MODEL_AUTH_EXEC_ARGS must be a JSON array of strings")
			}
			for _, value := range values {
				if value == nil {
					return model.Client{}, errors.New("JAGENT_MODEL_AUTH_EXEC_ARGS must be a JSON array of strings")
				}
				args = append(args, *value)
			}
		}
		timeout, err := time.ParseDuration(env("JAGENT_MODEL_AUTH_EXEC_TIMEOUT", "5m"))
		if err != nil || timeout < 0 {
			return model.Client{}, errors.New("JAGENT_MODEL_AUTH_EXEC_TIMEOUT must be a non-negative duration")
		}
		source, err = model.NewExecCredentialSource(cfg.BaseURL, path, args, timeout)
		if err != nil {
			return model.Client{}, err
		}
		cfg.UseExecCredential = true
		cfg.Key = ""
	}
	return model.Client{Config: cfg, ExecAuth: source, HTTP: model.NewHTTPClient(time.Duration(settings["JAGENT_MODEL_TIMEOUT_SECONDS"])*time.Second, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})}, nil
}

func modelCredentialPath(cfg model.Config) (string, error) {
	if path, set := os.LookupEnv("JAGENT_MODEL_AUTH_EXEC"); set {
		if path == "" {
			return "", nil
		}
		if !filepath.IsAbs(path) {
			return "", errors.New("JAGENT_MODEL_AUTH_EXEC must be an absolute path")
		}
		resolved, err := exec.LookPath(path)
		if err != nil {
			return "", fmt.Errorf("JAGENT_MODEL_AUTH_EXEC: %w", err)
		}
		return resolved, nil
	}
	if cfg.Key != "" || cfg.BaseURL == "" {
		return "", nil
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if path, err := exec.LookPath(filepath.Join(dir, "jagent-model-auth")); err == nil {
			return path, nil
		}
	}
	return "", nil
}
