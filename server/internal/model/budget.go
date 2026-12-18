package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var ErrContextLimit = errors.New("model context limit exceeded")

// EstimatedInputTokens estimates the serialized request, including reasoning, images and tools.
func EstimatedInputTokens(messages []Message, tools []Tool) int {
	return (inputBytes(messages, tools) + 2) / 3
}

func inputBytes(messages []Message, tools []Tool) int {
	var size int
	for _, m := range messages {
		copy := m
		parts, ok := m.Content.([]any)
		if objects, yes := m.Content.([]map[string]any); yes {
			ok = true
			for _, part := range objects {
				parts = append(parts, part)
			}
		}
		if ok {
			clean := make([]any, 0, len(parts))
			for _, part := range parts {
				if p, ok := part.(map[string]any); ok && p["type"] == "image_url" {
					size += 3 * 1600
					clean = append(clean, "[image]")
				} else {
					clean = append(clean, part)
				}
			}
			copy.Content = clean
		}
		raw, _ := json.Marshal(copy)
		size += len(raw) + 12
	}
	for _, t := range tools {
		b, _ := json.Marshal(wireTool{"function", t})
		size += len(b) + 8
	}
	return size
}

// InputLimitError records a local preflight rejection in the same units used for compaction.
type InputLimitError struct{ Estimated, Available, BytesToFree int }

func (e *InputLimitError) Error() string {
	return fmt.Sprintf("%s: estimated %d input tokens, %d available", ErrContextLimit, e.Estimated, e.Available)
}

func (e *InputLimitError) Unwrap() error { return ErrContextLimit }

func (c Config) AvailableInputTokens() int {
	reserve := c.MaxCompletionTokens
	if reserve == 0 {
		reserve = min(8192, max(1, c.Window/8))
	}
	return c.Window - reserve
}

func (c Config) CheckBudget(messages []Message, tools []Tool) error {
	if c.Window <= 0 {
		return nil
	}
	size := inputBytes(messages, tools)
	available := c.AvailableInputTokens()
	if tokens := (size + 2) / 3; tokens > available {
		return &InputLimitError{Estimated: tokens, Available: available, BytesToFree: size - available*3}
	}
	return nil
}

func contextRejection(status int, body []byte) bool {
	if status == 413 {
		return true
	}
	if status != 400 && status != 422 {
		return false
	}
	var v struct {
		Error struct {
			Message string
			Code    any
			Type    string
		}
	}
	_ = json.Unmarshal(body, &v)
	text := strings.ToLower(fmt.Sprint(v.Error.Code, " ", v.Error.Type, " ", v.Error.Message))
	for _, pattern := range []string{"context_length_exceeded", "context_window_exceeded", "maximum context length", "exceeds the context", "context window", "input is too long", "prompt is too long", "maximum input length", "上下文长度"} {
		if strings.Contains(text, pattern) {
			return true
		}
	}
	return false
}
