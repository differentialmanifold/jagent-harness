package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

const usage = `jagent-server [--server URL] [--admin-token-file PATH] COMMAND
  status
  users list
  users create --username NAME [--name DISPLAY_NAME]
  users approve CODE [--user ACCOUNT] [--yes]
  users reject CODE [--user ACCOUNT]
  users reset-password|revoke|enable --user ACCOUNT
  devices list [--user ACCOUNT]
Approval and device listing default to the local account.`

// A different working directory or release must never select a different database.
func adminPath(path, port string) (string, error) {
	if path != "" {
		return filepath.Abs(path)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".jagent", "admin", port+".token"), nil
}

func adminCredential(path string, create bool) (string, error) {
	if create {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return "", err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			token := store.Secret("jha_")
			_, err = file.WriteString(token + "\n")
			return token, errors.Join(err, file.Close())
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("operator credential unavailable: %w", err)
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return "", errors.New("operator credential must be an owner-only regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if len(token) < 32 || len(token) > 256 || strings.ContainsAny(token, " \r\n\t=") {
		return "", errors.New("invalid operator credential")
	}
	return token, nil
}

type operator struct {
	origin, token string
	client        http.Client
}

func newOperator(address, file string) (*operator, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("--server must be an HTTP(S) origin")
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if !local && (u.Scheme != "https" || file == "") {
		return nil, errors.New("remote administration requires HTTPS and an explicit --admin-token-file")
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	path, err := adminPath(file, port)
	if err != nil {
		return nil, err
	}
	token, err := adminCredential(path, false)
	if err != nil {
		return nil, err
	}
	return &operator{origin: u.Scheme + "://" + u.Host, token: token, client: http.Client{
		Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (o *operator) request(ctx context.Context, path string, body any, out any) error {
	method := http.MethodGet
	var input io.Reader
	if body != nil {
		method = http.MethodPost
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.origin+"/api/v1/"+path, input)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Admin "+o.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := o.client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot contact running Harness: %w", err)
	}
	defer res.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode != 200 {
		var problem struct{ Message string }
		_ = decoder.Decode(&problem)
		return fmt.Errorf("%s returned %s: %q", o.origin, res.Status, problem.Message)
	}
	return decoder.Decode(out)
}

func runCLI(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("jagent-server", flag.ContinueOnError)
	f.Usage = func() { fmt.Fprintln(os.Stderr, usage) }
	address := f.String("server", env("JAGENT_SERVER_URL", "http://127.0.0.1:"+env("AGENT_SERVER_PORT", "18181")), "Harness origin")
	file := f.String("admin-token-file", os.Getenv("JAGENT_ADMIN_TOKEN_FILE"), "Operator credential")
	user := f.String("user", "", "Account ID or username")
	login := f.String("username", "", "New username")
	name := f.String("name", "", "Display name")
	yes := f.Bool("yes", false, "Approve without interactive review")
	var words []string
	for len(args) > 0 {
		if err := f.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		args = f.Args()
		if len(args) > 0 {
			words = append(words, args[0])
			args = args[1:]
		}
	}
	var path, code string
	var body any
	if len(words) == 3 && words[0] == "users" && (words[1] == "approve" || words[1] == "reject") {
		code = words[2]
		words = words[:2]
	}
	if len(words) != 2 && !(len(words) == 1 && words[0] == "status") {
		return errors.New(usage)
	}
	command := strings.Join(words, " ")
	if command != "users create" && (*login != "" || *name != "") {
		return errors.New("--username and --name are only for users create. Select an existing account with --user")
	}
	switch command {
	case "status":
		path = "admin/status"
	case "users list":
		path = "admin/users"
	case "users create":
		if *login == "" {
			return errors.New("--username is required")
		}
		path = "admin/users"
		body = map[string]string{"username": *login, "name": *name}
	case "users reset-password", "users revoke", "users enable":
		if *user == "" {
			return errors.New("--user is required")
		}
		path = "admin/users/" + url.PathEscape(*user) + "/" + words[1]
		body = struct{}{}
	case "devices list":
		if *user == "" {
			*user = "local"
		}
		path = "admin/users/" + url.PathEscape(*user) + "/devices"
	case "users approve", "users reject":
		if code == "" {
			return errors.New(usage)
		}
		path = "pairings/" + words[1]
	default:
		return errors.New(usage)
	}
	o, err := newOperator(*address, *file)
	if err != nil {
		return err
	}
	if code != "" {
		var review struct {
			ID, Purpose string
			User        store.User
			Device      struct {
				Name, Platform, RunnerType string
				Tools                      []string
			}
		}
		data := map[string]string{"code": code, "user": *user}
		if err := o.request(ctx, "pairings/info", data, &review); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "%s on %s for %q (%s) from %q\n", review.Purpose, o.origin, review.User.Name, review.User.ID, review.Device.Name)
		if review.Purpose == "LOGIN" {
			fmt.Fprintln(os.Stderr, "This client will have full account access.")
		} else {
			fmt.Fprintf(os.Stderr, "Runner %q on %q with tools %q\n", review.Device.RunnerType, review.Device.Platform, review.Device.Tools)
		}
		if words[1] == "approve" && !*yes {
			fmt.Fprint(os.Stderr, "Type yes to approve this request: ")
			var confirm string
			if _, err := fmt.Scanln(&confirm); err != nil || confirm != "yes" {
				return errors.New("approval cancelled")
			}
		}
		data["id"], data["purpose"], data["userId"] = review.ID, review.Purpose, review.User.ID
		body = data
	}
	var result any
	if err := o.request(ctx, path, body, &result); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Harness:", o.origin)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}
