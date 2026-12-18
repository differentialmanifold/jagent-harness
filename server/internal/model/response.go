package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const MaxResponseAttempts = 3

// ResponseError contains safe diagnostics for the caller and the next request.
// Arguments may contain file contents, commands and secrets.
type ResponseError struct {
	Code, Reason, FinishReason string
	ToolName                   string
	ArgumentBytes              int
	Offset                     int64
	Usage                      *Usage
}

func (e *ResponseError) Error() string {
	if e.ToolName == "" {
		return e.Reason
	}
	if e.Code == "MODEL_OUTPUT_TRUNCATED" {
		return "The model reached its output token limit while preparing " + e.ToolName + "."
	}
	return "The model returned invalid arguments for " + e.ToolName + ". " + e.Reason
}

func (e *ResponseError) correction(next int) string {
	instruction := "Supply one valid JSON object for each tool's arguments, matching its schema."
	if e.Code == "MODEL_OUTPUT_TRUNCATED" {
		instruction = "Give a shorter answer or split large operations such as file writes into smaller tool calls across turns. Send only the next step."
	}
	if next == MaxResponseAttempts {
		instruction += " This is the last retry. Use at most one small tool call."
	}
	return e.Error() + " Regenerate the rejected response. No tools from it ran. Do not repeat previously completed actions. " + instruction
}

var safeToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func (r Reply) checked() (Reply, error) {
	reject := func(code, reason string, call *Call, offset int64) (Reply, error) {
		issue := &ResponseError{Code: code, Reason: reason, FinishReason: r.FinishReason, Usage: r.Usage, Offset: offset}
		if call != nil {
			issue.ToolName = "unknown"
			if safeToolName.MatchString(call.Function.Name) {
				issue.ToolName = call.Function.Name
			}
			issue.ArgumentBytes = len(call.Function.Arguments)
		}
		return Reply{Usage: r.Usage, FinishReason: r.FinishReason}, issue
	}

	// Even a syntactically valid call can belong to an incomplete batch.
	switch r.FinishReason {
	case "length":
		var last *Call
		if n := len(r.Message.Calls); n > 0 {
			last = &r.Message.Calls[n-1]
		}
		return reject("MODEL_OUTPUT_TRUNCATED", "The model reached its output token limit.", last, 0)
	case "content_filter":
		return Reply{}, errors.New("the provider filtered the model response")
	case "", "stop", "tool_calls", "function_call":
	default:
		return Reply{}, errors.New("the model returned an unexpected finish reason")
	}

	for i := range r.Message.Calls {
		call := &r.Message.Calls[i]
		err := json.Unmarshal([]byte(call.Function.Arguments), &call.ParsedArguments)
		if err == nil && call.ParsedArguments != nil {
			continue
		}
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			reason := fmt.Sprintf("Invalid JSON in tool arguments at byte %d.", syntax.Offset)
			if syntax.Error() == "unexpected end of JSON input" {
				reason = "Tool arguments ended before the JSON object was complete."
			}
			return reject("INVALID_TOOL_JSON", reason, call, syntax.Offset)
		}
		kind := "null"
		if mismatch, ok := err.(*json.UnmarshalTypeError); ok {
			// A numeric overflow includes the raw value in mismatch.Value.
			if strings.HasPrefix(mismatch.Value, "number ") {
				return reject("INVALID_TOOL_JSON", "A number in the tool arguments is out of range.", call, mismatch.Offset)
			}
			kind = mismatch.Value
		}
		return reject("INVALID_TOOL_ARGUMENT_TYPE", "Expected a JSON object. Received JSON type "+kind+".", call, 0)
	}
	return r, nil
}
