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
	"slices"
	"sort"
	"strconv"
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

// Some compatible endpoints return a complete arguments object instead of
// a JSON-encoded string. Keep the same representation for both forms.
func (f *Function) UnmarshalJSON(data []byte) error {
	var wire struct {
		Name      string
		Arguments json.RawMessage
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*f = Function{Name: wire.Name}
	if len(wire.Arguments) == 0 {
		return nil
	}
	if wire.Arguments[0] != '"' {
		f.Arguments = string(wire.Arguments)
		return nil
	}
	return json.Unmarshal(wire.Arguments, &f.Arguments)
}

type Call struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function Function `json:"function"`
	// Populated only after all streamed fragments have been assembled.
	ParsedArguments map[string]any `json:"-"`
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
	ImageFallback                HTTPError `json:"imageFallback,omitempty"`
	Temperature                  *float64
	Window                       int
	MaxCompletionTokens          int
	Attempts                     int
	InitialDelay, MaxDelay       time.Duration
}
type Client struct {
	Config      Config
	HTTP        *http.Client
	ExecAuth    *ExecCredentialSource
	RequireTool bool
	OnRetry     func(nextAttempt int, issue *ResponseError) error
}
type Usage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Total      int `json:"total_tokens"`
}
type Reply struct {
	Message      Message
	Usage        *Usage
	FinishReason string
}
type wireTool struct {
	Type     string `json:"type"`
	Function Tool   `json:"function"`
}

func (c Client) Complete(ctx context.Context, messages []Message, tools []Tool, emit func(string, string)) (Reply, error) {
	// Retry a rejected generation only. Every attempt sees the same accepted
	// history plus at most one correction, never a partial assistant message.
	base := slices.Clip(messages)
	for attempt := 1; ; attempt++ {
		resp, _, err := c.request(ctx, messages, tools)
		if err != nil {
			return Reply{}, err
		}
		reply, err := readReply(resp, emit)
		if err == nil || attempt == MaxResponseAttempts {
			return reply, err
		}
		var issue *ResponseError
		switch {
		case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
			// Resend the same request, including any previous correction.
			issue = &ResponseError{Code: "MODEL_RESPONSE_INTERRUPTED", Reason: "The model response ended unexpectedly.", Usage: reply.Usage, FinishReason: reply.FinishReason}
		case errors.As(err, &issue):
			messages = append(base, Message{Role: "system", Content: issue.correction(attempt + 1)})
		default:
			return reply, err
		}
		if err := ctx.Err(); err != nil {
			return Reply{}, err
		}
		if c.OnRetry != nil {
			if err := c.OnRetry(attempt+1, issue); err != nil {
				return Reply{}, err
			}
		}
	}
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

// RateLimitError reports a provider's requested wait, or zero if unspecified.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string { return e.Unwrap().Error() }
func (e *RateLimitError) Unwrap() error { return HTTPError(http.StatusTooManyRequests) }

func retryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil && when.After(now) {
		return when.Sub(now)
	}
	return 0
}

func (c Client) request(ctx context.Context, messages []Message, tools []Tool) (*http.Response, string, error) {
	cfg := c.Config
	if err := cfg.CheckBudget(messages, tools); err != nil {
		return nil, "", err
	}
	request := map[string]any{"model": cfg.Model, "messages": messages, "stream": cfg.Stream}
	if cfg.MaxCompletionTokens > 0 {
		request["max_completion_tokens"] = cfg.MaxCompletionTokens
	}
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
			return resp, key, nil
		}
		retry := true
		if err == nil {
			detail, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
			resp.Body.Close()
			if ctx.Err() != nil {
				return nil, "", ctx.Err()
			}
			status := HTTPError(resp.StatusCode)
			if readErr != nil && !status.Retryable() {
				return nil, "", fmt.Errorf("%w: %w", status, readErr)
			}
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
				return nil, "", fmt.Errorf("%w: %w", ErrContextLimit, status)
			}
			err = status
			retry = status.Retryable()
			if status == http.StatusTooManyRequests {
				wait := retryAfter(resp.Header.Get("Retry-After"), time.Now())
				err = &RateLimitError{RetryAfter: wait}
				// Leave longer waits to the caller instead of retrying too soon.
				retry = wait <= cfg.MaxDelay
				delay = max(delay, wait)
			}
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
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		return readStream(resp.Body, emit)
	}
	var result struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Message Message `json:"message"`
			Finish  string  `json:"finish_reason"`
		} `json:"choices"`
		Usage *Usage `json:"usage"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&result); err != nil {
		return Reply{}, err
	}
	if err := providerError(result.Error); err != nil {
		return Reply{}, err
	}
	if len(result.Choices) == 0 {
		return Reply{}, errors.New("model returned no choices")
	}
	choice := result.Choices[0]
	msg := choice.Message
	reply, err := (Reply{Message: msg, Usage: result.Usage, FinishReason: choice.Finish}).checked()
	if err != nil {
		return reply, err
	}
	if msg.Reasoning != "" {
		emit("message_reasoning_update", msg.Reasoning)
	}
	if s, ok := msg.Content.(string); ok && s != "" {
		emit("message_update", s)
	}
	return reply, nil
}

func providerError(raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if contextRejection(400, []byte(`{"error":`+string(raw)+"}")) {
		return ErrContextLimit
	}
	return errors.New("provider reported an error")
}

// An SSE event can span multiple data lines. Accept complete JSON lines
// without an intervening blank line as well, as some gateways emit them.
func streamData(scanner *bufio.Scanner) (string, error) {
	var data strings.Builder
	var errorEvent, terminated bool
	for scanner.Scan() {
		line := scanner.Text()
		if name, ok := strings.CutPrefix(line, "event:"); ok {
			errorEvent = strings.TrimSpace(name) == "error"
			continue
		}
		if line == "" && (data.Len() > 0 || errorEvent) {
			terminated = true
			break
		}
		value, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if !errorEvent && data.Len() == 0 && (value == "[DONE]" || json.Valid([]byte(value))) {
			return value, nil
		}
		if data.Len() > 0 {
			data.WriteByte('\n')
		}
		if data.Len()+len(value) > 8<<20 {
			return "", errors.New("model stream event exceeds size limit")
		}
		data.WriteString(value)
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if errorEvent {
		if contextRejection(400, []byte(data.String())) {
			return "", ErrContextLimit
		}
		return "", errors.New("provider reported a stream error")
	}
	if data.Len() == 0 {
		return "", io.EOF
	}
	// A clean HTTP close can still cut the final SSE event in mid-JSON.
	if !terminated && !json.Valid([]byte(data.String())) {
		return "", io.ErrUnexpectedEOF
	}
	return data.String(), nil
}

type streamCall struct {
	Index *int `json:"index"`
	Call
}

// Providers can identify fragments by index, ID, or both. Never combine
// fragments when the stream leaves more than one possible destination.
func mergeCall(calls []*streamCall, part streamCall) ([]*streamCall, error) {
	var target *streamCall
	if part.Index == nil && part.ID == "" {
		if len(calls) > 1 {
			return nil, errors.New("ambiguous tool call fragment")
		}
		if len(calls) == 1 {
			target = calls[0]
		}
	} else {
		for _, call := range calls {
			indexed := call.Index != nil && part.Index != nil
			identified := call.ID != "" && part.ID != ""
			if indexed && *call.Index == *part.Index || identified && call.ID == part.ID {
				if target != nil || indexed && *call.Index != *part.Index || identified && call.ID != part.ID {
					return nil, errors.New("conflicting streamed tool call identity")
				}
				target = call
			}
		}
	}
	if target == nil {
		part.Type = "function"
		return append(calls, &part), nil
	}
	if part.Index != nil {
		target.Index = part.Index
	}
	if part.ID != "" {
		target.ID = part.ID
	}
	target.Function.Name += part.Function.Name
	target.Function.Arguments += part.Function.Arguments
	return calls, nil
}

func readStream(reader io.Reader, emit func(string, string)) (Reply, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 8192), 8<<20)
	var content, reason strings.Builder
	var calls []*streamCall
	var reply Reply
	for {
		data, err := streamData(scanner)
		if err == io.EOF {
			if reply.FinishReason == "" {
				return reply, io.ErrUnexpectedEOF
			}
			break
		}
		if err != nil {
			return reply, err
		}
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Finish string `json:"finish_reason"`
				Delta  struct {
					Content string       `json:"content"`
					Reason  string       `json:"reasoning_content"`
					Calls   []streamCall `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *Usage          `json:"usage"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return reply, err
		}
		if err := providerError(chunk.Error); err != nil {
			return reply, err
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
			if reply.FinishReason != "" && choice.Finish != reply.FinishReason {
				return Reply{}, errors.New("conflicting model finish reasons")
			}
			reply.FinishReason = choice.Finish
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
			calls, err = mergeCall(calls, part)
			if err != nil {
				return reply, err
			}
		}
	}
	reply.Message = Message{Role: "assistant", Content: content.String(), Reasoning: reason.String()}
	sort.SliceStable(calls, func(i, j int) bool {
		a, b := calls[i].Index, calls[j].Index
		return a != nil && (b == nil || *a < *b)
	})
	for i, call := range calls {
		if call.ID == "" {
			call.ID = fmt.Sprintf("call_stream_%d", i)
		}
		reply.Message.Calls = append(reply.Message.Calls, call.Call)
	}
	return reply.checked()
}
