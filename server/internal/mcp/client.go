// Package mcp implements the streamable HTTP transport used by remote tools.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/idlehttp"
)

type Config struct {
	Description string            `json:"description,omitempty"`
	URL         string            `json:"url"`
	Transport   string            `json:"transport"`
	Exposure    string            `json:"exposure"`
	Enabled     bool              `json:"enabled"`
	Headers     map[string]string `json:"headers"`
	Connect     int               `json:"connectTimeoutSeconds"`
	Timeout     int               `json:"requestTimeoutSeconds"`
	Tools       []string          `json:"enabledTools"`
}

func (c *Config) UnmarshalJSON(b []byte) error {
	type plain Config
	v := struct {
		plain
		Type string `json:"type"`
	}{plain: plain{Enabled: true, Transport: "streamable-http", Exposure: "eager", Connect: 10, Timeout: 60}}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*c = Config(v.plain)
	if v.Type != "" {
		c.Transport = v.Type
	}
	switch strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(c.Transport)) {
	case "http", "streamablehttp":
		c.Transport = "streamable-http"
	default:
		return errors.New("unsupported MCP transport")
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("invalid MCP URL")
	}
	if c.Exposure != "eager" && c.Exposure != "on_skill" || c.Connect < 1 || c.Timeout < 1 || c.Connect > 3600 || c.Timeout > 3600 {
		return errors.New("invalid MCP exposure or timeout")
	}
	for k, v := range c.Headers {
		if strings.ContainsAny(k+v, "\r\n") || slices.Contains([]string{"host", "content-length", "content-type", "accept", "mcp-session-id", "mcp-protocol-version"}, strings.ToLower(k)) {
			return errors.New("invalid MCP header")
		}
	}
	return nil
}

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"inputSchema"`
}
type Client struct {
	Config           Config
	client           *http.Client
	seq              atomic.Uint64
	mu               sync.Mutex
	version, session string
	tools            []Tool
}

func New(config Config) *Client {
	base := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{Config: config, client: idlehttp.New(base, time.Duration(config.Connect)*time.Second, time.Duration(config.Timeout)*time.Second)}
}

func (c Config) UsesEnvironment() bool {
	for _, value := range c.Headers {
		if variable.MatchString(value) {
			return true
		}
	}
	return false
}

var variable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func (c *Client) exchange(ctx context.Context, method string, params any, notification bool) (json.RawMessage, error) {
	id := c.seq.Add(1)
	data := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		data["params"] = params
	}
	if !notification {
		data["id"] = id
	}
	b, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.Config.URL, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	if c.version != "" {
		req.Header.Set("MCP-Protocol-Version", c.version)
	}
	for k, v := range c.Config.Headers {
		missing := false
		val := variable.ReplaceAllStringFunc(v, func(m string) string {
			value, ok := os.LookupEnv(m[2 : len(m)-1])
			if !ok {
				missing = true
			}
			return value
		})
		if missing {
			return nil, errors.New("missing MCP environment setting")
		}
		req.Header.Set(k, val)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("MCP HTTP %d", resp.StatusCode)
	}
	if method == "initialize" {
		c.session = resp.Header.Get("Mcp-Session-Id")
	}
	if notification {
		return nil, nil
	}
	type envelope struct {
		ID     uint64          `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	var e envelope
	stream := io.LimitReader(resp.Body, 32<<20)
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		scan := bufio.NewScanner(stream)
		scan.Buffer(make([]byte, 4096), 8<<20)
		var lines []string
		for scan.Scan() {
			line := scan.Text()
			if v, ok := strings.CutPrefix(line, "data:"); ok {
				lines = append(lines, strings.TrimSpace(v))
				continue
			}
			if line == "" && len(lines) > 0 {
				e = envelope{}
				err = json.Unmarshal([]byte(strings.Join(lines, "\n")), &e)
				lines = nil
				if err != nil {
					return nil, err
				}
				if e.ID == id {
					break
				}
			}
		}
		if err = scan.Err(); err != nil {
			return nil, err
		}
	} else if err = json.NewDecoder(stream).Decode(&e); err != nil {
		return nil, err
	}
	if e.ID != id {
		return nil, errors.New("unexpected MCP response ID")
	}
	if e.Error != nil {
		return nil, fmt.Errorf("MCP returned an error: %s", e.Error.Message)
	}
	if len(e.Result) == 0 {
		return nil, errors.New("missing MCP result")
	}
	return e.Result, nil
}

// KnownTools returns metadata from past discovery without initiating or
// waiting for network activity. The dispatching Agent never connects to MCP.
func (c *Client) KnownTools() []Tool {
	if !c.mu.TryLock() {
		return nil
	}
	defer c.mu.Unlock()
	return slices.Clone(c.tools)
}

func (c *Client) Discover(ctx context.Context) (string, []Tool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tools != nil {
		return c.version, c.tools, nil
	}
	c.session = ""
	c.version = ""
	raw, err := c.exchange(ctx, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "JAgentHarness", "version": "1"}}, false)
	if err != nil {
		return "", nil, err
	}
	var init struct {
		Version string `json:"protocolVersion"`
	}
	if err = json.Unmarshal(raw, &init); err != nil {
		return "", nil, err
	}
	c.version = init.Version
	if _, err = c.exchange(ctx, "notifications/initialized", nil, true); err != nil {
		return "", nil, err
	}
	var cursor string
	seen := map[string]bool{}
	tools := []Tool{}
	for {
		params := map[string]string{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err = c.exchange(ctx, "tools/list", params, false)
		if err != nil {
			return "", nil, err
		}
		var page struct {
			Tools []Tool `json:"tools"`
			Next  string `json:"nextCursor"`
		}
		if err = json.Unmarshal(raw, &page); err != nil {
			return "", nil, err
		}
		tools = append(tools, page.Tools...)
		cursor = page.Next
		if cursor == "" {
			break
		}
		if seen[cursor] || len(tools) > 10000 {
			return "", nil, errors.New("invalid MCP tools pagination")
		}
		seen[cursor] = true
	}
	c.tools = tools
	return c.version, tools, nil
}
func (c *Client) Call(ctx context.Context, name string, args any) (json.RawMessage, error) {
	_, tools, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(tools, func(t Tool) bool { return t.Name == name }) {
		return nil, errors.New("unknown MCP tool")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	result, err := c.exchange(ctx, "tools/call", map[string]any{"name": name, "arguments": args}, false)
	if err != nil {
		c.tools = nil
	}
	return result, err
}

var invalidName = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func ModelName(server, tool string) string {
	name := invalidName.ReplaceAllString(server, "_") + "__" + invalidName.ReplaceAllString(tool, "_")
	if len(name) <= 64 {
		return name
	}
	return fmt.Sprintf("%s_%x", name[:55], sha256.Sum256([]byte(name)))[:64]
}
