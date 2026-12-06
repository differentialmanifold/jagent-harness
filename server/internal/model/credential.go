package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const maxCredentialOutput = 16 << 10

// ExecCredentialSource is one server-owned credential source for one model URL.
type ExecCredentialSource struct {
	baseURL, executable string
	args                []string
	timeout             time.Duration
}

func NewExecCredentialSource(baseURL, executable string, args []string, timeout time.Duration) (*ExecCredentialSource, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(baseURL, "#") ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("credential plugin requires a valid HTTP(S) model base URL without credentials, query, or fragment")
	}
	if !filepath.IsAbs(executable) || strings.IndexByte(executable, 0) >= 0 {
		return nil, errors.New("credential plugin executable must be an absolute path")
	}
	for _, arg := range args {
		if strings.IndexByte(arg, 0) >= 0 {
			return nil, errors.New("invalid credential plugin argument")
		}
	}
	if timeout < 0 {
		return nil, errors.New("credential plugin timeout must be non-negative")
	}
	return &ExecCredentialSource{baseURL: baseURL, executable: executable, args: append([]string{"get"}, args...), timeout: timeout}, nil
}

// SameBaseURL compares the endpoints used to construct a chat completions request.
func SameBaseURL(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

func (s *ExecCredentialSource) get(ctx context.Context, baseURL string) (string, error) {
	if s == nil {
		return "", errors.New("model credential plugin is not configured")
	}
	if !SameBaseURL(baseURL, s.baseURL) {
		return "", errors.New("credential plugin is not configured for this model URL")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.timeout > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, s.timeout)
		defer stop()
	}
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, s.executable, s.args...)
	cmd.WaitDelay = time.Second
	cmd.Env = pluginEnvironment()
	cmd.Stdin = strings.NewReader("{\"version\":1}\n")
	out := &credentialOutput{cancel: cancel}
	cmd.Stdout = out // Stderr is discarded; never forward plugin output to logs or API errors.
	err := cmd.Run()
	switch {
	case out.exceeded:
		return "", errors.New("credential plugin output exceeded 16 KiB")
	case ctx.Err() != nil:
		return "", fmt.Errorf("credential plugin: %w", ctx.Err())
	case err != nil:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("credential plugin exited with code %d", exit.ExitCode())
		}
		return "", errors.New("failed to run credential plugin")
	}
	var cred struct {
		Version     int        `json:"version"`
		BearerToken *string    `json:"bearerToken"`
		ExpiresAt   *time.Time `json:"expiresAt"`
	}
	if json.Unmarshal(out.buf.Bytes(), &cred) != nil || cred.Version != 1 || cred.BearerToken == nil || !validBearerToken(*cred.BearerToken) {
		return "", errors.New("invalid credential plugin response")
	}
	if cred.ExpiresAt != nil && !time.Now().Before(*cred.ExpiresAt) {
		return "", errors.New("credential plugin returned an expired token")
	}
	return *cred.BearerToken, nil
}

func validBearerToken(token string) bool {
	for i := range len(token) {
		if token[i] <= ' ' || token[i] >= 0x7f {
			return false
		}
	}
	return true
}

type credentialOutput struct {
	buf      bytes.Buffer
	cancel   context.CancelFunc
	exceeded bool
}

func (w *credentialOutput) Write(p []byte) (int, error) {
	if len(p) > maxCredentialOutput-w.buf.Len() {
		w.exceeded = true
		w.cancel()
		return 0, errors.New("credential plugin output limit exceeded")
	}
	return w.buf.Write(p)
}

func pluginEnvironment() []string {
	out := []string{}
	for _, line := range os.Environ() {
		key, _, _ := strings.Cut(line, "=")
		switch strings.ToUpper(key) {
		case "PATH", "HOME", "USERPROFILE", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR",
			"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR",
			"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS", "LANG", "LC_ALL":
			out = append(out, line)
		}
	}
	return out
}
