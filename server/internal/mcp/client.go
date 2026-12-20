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

const Version = "2026-07-28"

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
		if !token.MatchString(k) || strings.HasPrefix(strings.ToLower(k), "mcp-") || strings.ContainsAny(v, "\r\n") || slices.Contains([]string{"host", "content-length", "content-type", "accept"}, strings.ToLower(k)) {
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
	Config  Config
	client  *http.Client
	seq     atomic.Uint64
	mu      sync.Mutex
	tools   []Tool
	expires time.Time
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

func (c *Client) exchange(ctx context.Context, method string, params map[string]any, headers http.Header) (json.RawMessage, error) {
	id := c.seq.Add(1)
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    Version,
		"io.modelcontextprotocol/clientCapabilities": struct{}{},
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "JAgentHarness", "version": "1"},
	}
	data := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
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
	req.Header.Set("MCP-Protocol-Version", Version)
	req.Header.Set("Mcp-Method", method)
	for k, v := range headers {
		req.Header[k] = v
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
	var result struct {
		ResultType string `json:"resultType"`
	}
	if err := json.Unmarshal(e.Result, &result); err != nil || result.ResultType != "complete" {
		return nil, fmt.Errorf("expected complete MCP %s result, got %q", Version, result.ResultType)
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
	if !time.Now().Before(c.expires) {
		return nil
	}
	return slices.Clone(c.tools)
}

func (c *Client) Discover(ctx context.Context) (string, []Tool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return Version, c.tools, nil
	}
	var cursor string
	seen := map[string]bool{}
	tools := []Tool{}
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := c.exchange(ctx, "tools/list", params, nil)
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
		for _, t := range page.Tools {
			if _, err := toolHeaders(t, nil); err == nil {
				tools = append(tools, t)
			}
		}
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
	c.expires = time.Now().Add(time.Minute)
	return Version, tools, nil
}
func (c *Client) Call(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	_, tools, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(tools, func(t Tool) bool { return t.Name == name })
	if idx < 0 {
		return nil, errors.New("unknown MCP tool")
	}
	if args == nil {
		args = map[string]any{}
	}
	headers, err := toolHeaders(tools[idx], args)
	if err != nil {
		return nil, err
	}
	return c.exchange(ctx, "tools/call", map[string]any{"name": name, "arguments": args}, headers)
}

var invalidName = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func ModelName(server, tool string) string {
	name := invalidName.ReplaceAllString(server, "_") + "__" + invalidName.ReplaceAllString(tool, "_")
	if len(name) <= 64 {
		return name
	}
	return fmt.Sprintf("%s_%x", name[:55], sha256.Sum256([]byte(name)))[:64]
}
