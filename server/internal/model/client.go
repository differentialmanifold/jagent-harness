// Package model implements the OpenAI-compatible chat completion protocol.
package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}
type Function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type Call struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function Function `json:"function"`
}
type Message struct {
	Role      string `json:"role"`
	Content   any    `json:"content"`
	Reasoning string `json:"reasoning_content,omitempty"`
	Calls     []Call `json:"tool_calls,omitempty"`
	CallID    string `json:"tool_call_id,omitempty"`
}
type Config struct {
	BaseURL, Key, Model          string
	UseExecCredential            bool `json:"useExecCredential,omitempty"`
	Stream, IncludeUsage, Images bool
	Temperature                  *float64
	Window                       int
	Attempts                     int
	InitialDelay, MaxDelay       time.Duration
}
type Client struct {
	Config      Config
	HTTP        *http.Client
	ExecAuth    *ExecCredentialSource
	RequireTool bool
}
type Usage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Total      int `json:"total_tokens"`
}
type Reply struct {
	Message Message
	Usage   *Usage
}
type wireTool struct {
	Type     string `json:"type"`
	Function Tool   `json:"function"`
}

func (c Client) Complete(ctx context.Context, messages []Message, tools []Tool, emit func(string, string)) (Reply, error) {
	resp, _, err := c.request(ctx, messages, tools)
	if err != nil {
		return Reply{}, err
	}
	return readReply(resp, emit)
}

// TestConnection returns the provider's text with the credential used for the successful attempt masked.
func (c Client) TestConnection(ctx context.Context) (string, error) {
	messages := []Message{{Role: "system", Content: "Reply briefly to confirm this connection works."}, {Role: "user", Content: "Hello"}}
	resp, key, err := c.request(ctx, messages, nil)
	if err != nil {
		return "", err
	}
	r, err := readReply(resp, func(string, string) {})
	if err != nil {
		return "", err
	}
	reply, ok := r.Message.Content.(string)
	if !ok {
		raw, err := json.Marshal(r.Message.Content)
		if err != nil {
			return "", err
		}
		reply = string(raw)
		// Match the escaped form when returning structured content as JSON text.
		quotedKey, _ := json.Marshal(key)
		key = string(quotedKey[1 : len(quotedKey)-1])
	}
	if key != "" {
		reply = strings.ReplaceAll(reply, key, "[redacted]")
	}
	return reply, nil
}

type HTTPError int

func (e HTTPError) Error() string   { return fmt.Sprintf("model returned HTTP %d", int(e)) }
func (e HTTPError) Retryable() bool { return e == 429 || e == 408 || e >= 500 }

func (c Client) request(ctx context.Context, messages []Message, tools []Tool) (*http.Response, string, error) {
	cfg := c.Config
	if err := CheckBudget(messages, tools, cfg.Window); err != nil {
		return nil, "", err
	}
	request := map[string]any{"model": cfg.Model, "messages": messages, "stream": cfg.Stream}
	if cfg.Temperature != nil {
		request["temperature"] = *cfg.Temperature
	}
	if cfg.Stream && cfg.IncludeUsage {
		request["stream_options"] = map[string]bool{"include_usage": true}
	}
	if len(tools) > 0 {
		desc := make([]wireTool, len(tools))
		for i, t := range tools {
			desc[i] = wireTool{"function", t}
		}
		request["tools"] = desc
		if c.RequireTool {
			request["tool_choice"] = "required"
		}
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, "", err
	}
	delay := cfg.InitialDelay
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(cfg.BaseURL, "/")+"/chat/completions", bytes.NewReader(payload))
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		key := cfg.Key
		if cfg.UseExecCredential {
			key, err = c.ExecAuth.get(ctx, cfg.BaseURL)
			if err != nil {
				return nil, "", err
			}
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := c.HTTP.Do(req)
		if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			resp.Body = withIdleTimeout(resp.Body, c.HTTP, ctx)
			return resp, key, nil
		}
		retry := true
		if err == nil {
			detail, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
			resp.Body.Close()
			// Some compatible providers only accept their default choice.
			if (resp.StatusCode == 400 || resp.StatusCode == 422) && request["tool_choice"] != nil && strings.Contains(strings.ToLower(string(detail)), "tool_choice") {
				delete(request, "tool_choice")
				payload, err = json.Marshal(request)
				if err != nil {
					return nil, "", err
				}
				attempt--
				continue
			}
			if contextRejection(resp.StatusCode, detail) {
				return nil, "", fmt.Errorf("%w: provider returned HTTP %d", ErrContextLimit, resp.StatusCode)
			}
			status := HTTPError(resp.StatusCode)
			err = status
			retry = status.Retryable()
		}
		if !retry || attempt >= cfg.Attempts {
			return nil, "", err
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(delay):
		}
		delay = min(cfg.MaxDelay, delay*2)
	}
}

func readReply(resp *http.Response, emit func(string, string)) (Reply, error) {
	defer resp.Body.Close()
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		return readStream(resp.Body, emit)
	}
	var result struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
		Usage *Usage `json:"usage"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&result); err != nil {
		return Reply{}, err
	}
	if len(result.Choices) == 0 {
		return Reply{}, errors.New("model returned no choices")
	}
	msg := result.Choices[0].Message
	if msg.Reasoning != "" {
		emit("message_reasoning_update", msg.Reasoning)
	}
	if s, ok := msg.Content.(string); ok && s != "" {
		emit("message_update", s)
	}
	return Reply{msg, result.Usage}, nil
}

func readStream(reader io.Reader, emit func(string, string)) (Reply, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 8192), 8<<20)
	var content, reason strings.Builder
	calls := map[int]*Call{}
	var reply Reply
	complete := false
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			complete = true
			break
		}
		var chunk struct {
			Choices []struct {
				Finish string `json:"finish_reason"`
				Delta  struct {
					Content string `json:"content"`
					Reason  string `json:"reasoning_content"`
					Calls   []struct {
						Index int `json:"index"`
						Call
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *Usage          `json:"usage"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return reply, err
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			if contextRejection(400, []byte(data)) {
				return reply, ErrContextLimit
			}
			return reply, errors.New("provider reported a stream error")
		}
		if chunk.Usage != nil {
			reply.Usage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		delta := choice.Delta
		if choice.Finish != "" {
			complete = true
		}
		if delta.Content != "" {
			content.WriteString(delta.Content)
			emit("message_update", delta.Content)
		}
		if delta.Reason != "" {
			reason.WriteString(delta.Reason)
			emit("message_reasoning_update", delta.Reason)
		}
		for _, part := range delta.Calls {
			call := calls[part.Index]
			if call == nil {
				call = &Call{Type: "function"}
				calls[part.Index] = call
			}
			call.ID += part.ID
			call.Function.Name += part.Function.Name
			call.Function.Arguments += part.Function.Arguments
		}
	}
	if err := scanner.Err(); err != nil {
		return reply, err
	}
	if !complete {
		return reply, io.ErrUnexpectedEOF
	}
	reply.Message = Message{Role: "assistant", Content: content.String(), Reasoning: reason.String()}
	indexes := make([]int, 0, len(calls))
	for i := range calls {
		indexes = append(indexes, i)
	}
	sort.Ints(indexes)
	for _, i := range indexes {
		reply.Message.Calls = append(reply.Message.Calls, *calls[i])
	}
	return reply, nil
}
