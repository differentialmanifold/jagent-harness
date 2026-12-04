package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var ErrContextLimit = errors.New("model context limit exceeded")

// Count the same fields that Complete sends, including tool schemas and reasoning.
// For providers without a tokenizer this is an estimate; their rejection is authoritative.
func CheckBudget(messages []Message, tools []Tool, window int) error {
	if window <= 0 {
		return nil
	}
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
	tokens := (size + 2) / 3
	reserve := min(8192, max(1, window/8))
	if tokens > window-reserve {
		return fmt.Errorf("%w: estimated %d input tokens, %d available", ErrContextLimit, tokens, window-reserve)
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
