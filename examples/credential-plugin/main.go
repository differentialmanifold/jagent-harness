// Credential plugin demo: only "get". Login is simulated; all tokens are fake.
// Protocol: {"version":1} on stdin; one credential object on stdout.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

type credential struct {
	Version     int       `json:"version"`
	BearerToken string    `json:"bearerToken"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

func get(ctx context.Context, state string, delay time.Duration) (credential, error) {
	data, err := os.ReadFile(state)
	if err == nil {
		var cached credential
		if json.Unmarshal(data, &cached) == nil && cached.Version == 1 &&
			strings.HasPrefix(cached.BearerToken, "DEMO_ONLY_") &&
			time.Until(cached.ExpiresAt) > 30*time.Second {
			return cached, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return credential{}, fmt.Errorf("read demo cache: %w", err)
	}

	// Replace this call with your provider's login/refresh and storage logic.
	fmt.Fprintln(os.Stderr, "No valid cached token; starting simulated login...")
	token, err := mockLogin(ctx, delay)
	if err != nil {
		return credential{}, err
	}
	if err := save(state, token); err != nil {
		return credential{}, fmt.Errorf("save demo cache: %w", err)
	}
	return token, nil
}

func mockLogin(ctx context.Context, delay time.Duration) (credential, error) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return credential{}, ctx.Err()
	case <-timer.C:
	}
	if err := ctx.Err(); err != nil {
		return credential{}, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return credential{}, err
	}
	return credential{1, "DEMO_ONLY_" + hex.EncodeToString(nonce[:]), time.Now().UTC().Add(10 * time.Minute)}, nil
}

func save(path string, value credential) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".credential-demo-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(value)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

func run() error {
	if len(os.Args) < 2 || os.Args[1] != "get" {
		return errors.New("usage: credential-plugin-demo get --state PATH [--login-delay 2s] [--timeout 0]")
	}
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	state := fs.String("state", "", "path to the fake-token cache")
	delay := fs.Duration("login-delay", 2*time.Second, "simulated login duration")
	timeout := fs.Duration("timeout", 0, "optional plugin-side timeout; zero disables it")
	if err := fs.Parse(os.Args[2:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || *state == "" || *delay < 0 || *timeout < 0 {
		return errors.New("get requires --state and non-negative durations")
	}
	var req struct {
		Version int `json:"version"`
	}
	dec := json.NewDecoder(io.LimitReader(os.Stdin, 4096))
	if err := dec.Decode(&req); err != nil || req.Version != 1 {
		return errors.New("invalid request or unsupported protocol version")
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return errors.New("expected one JSON request")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}
	cred, err := get(ctx, *state, *delay)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(cred)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
