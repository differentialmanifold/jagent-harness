package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestResponseValidation(t *testing.T) {
	for _, tc := range []struct{ arguments, finish, code string }{
		{`"{"`, "length", "MODEL_OUTPUT_TRUNCATED"},
		{`{}`, "length", "MODEL_OUTPUT_TRUNCATED"},
		{`"{"`, "tool_calls", "INVALID_TOOL_JSON"},
		{`""`, "tool_calls", "INVALID_TOOL_JSON"},
		{`"null"`, "tool_calls", "INVALID_TOOL_ARGUMENT_TYPE"},
		{`null`, "tool_calls", "INVALID_TOOL_ARGUMENT_TYPE"},
		{`{"amount":1e999}`, "tool_calls", "INVALID_TOOL_JSON"},
		{`[]`, "tool_calls", "INVALID_TOOL_ARGUMENT_TYPE"},
		{`true`, "tool_calls", "INVALID_TOOL_ARGUMENT_TYPE"},
		{`"42"`, "tool_calls", "INVALID_TOOL_ARGUMENT_TYPE"},
		{`{"path":"ok"}`, "tool_calls", ""},
	} {
		body := fmt.Sprintf(`{"choices":[{"finish_reason":%q,"message":{"tool_calls":[{"id":"one","function":{"name":"read","arguments":%s}}]}}]}`, tc.finish, tc.arguments)
		r, err := readReply(&http.Response{Body: io.NopCloser(strings.NewReader(body))}, func(string, string) {})
		if r.FinishReason != tc.finish {
			t.Fatalf("lost finish reason for %s: %v", body, err)
		}
		if tc.code == "" {
			if err != nil || r.Message.Calls[0].ParsedArguments["path"] != "ok" {
				t.Fatal(r, err)
			}
			continue
		}
		var issue *ResponseError
		if !errors.As(err, &issue) || issue.Code != tc.code || len(r.Message.Calls) != 0 || strings.Contains(err.Error(), "1e999") {
			t.Fatalf("%s: got %+v, %v", body, r, err)
		}
	}
}

func TestTruncatedTextRecovery(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Limit    int `json:"max_completion_tokens"`
					Messages []Message
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Limit != 100 {
					t.Error(req, err)
				}
				if calls.Add(1) == 1 {
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						writeSSE(w, contentEvent("private draft"))
						writeSSE(w, `{"choices":[{"finish_reason":"length"}]}`)
						writeSSE(w, "[DONE]")
					} else {
						fmt.Fprint(w, `{"choices":[{"message":{"content":"private draft"},"finish_reason":"length"}]}`)
					}
					return
				}
				if len(req.Messages) != 2 || req.Messages[1].Role != "system" || strings.Contains(req.Messages[1].Content.(string), "private draft") {
					t.Error(req.Messages)
				}
				fmt.Fprint(w, `{"choices":[{"message":{"content":"short answer"},"finish_reason":"stop"}]}`)
			}))
			defer s.Close()
			client := Client{HTTP: s.Client(), Config: Config{BaseURL: s.URL, Stream: stream, Window: 1024, MaxCompletionTokens: 100}}
			if client.Config.AvailableInputTokens() != 924 {
				t.Fatal("output budget not reserved")
			}
			reply, err := client.Complete(t.Context(), []Message{{Role: "user", Content: "hello"}}, nil, func(string, string) {})
			if err != nil || reply.Message.Content != "short answer" || calls.Load() != 2 {
				t.Fatal(reply, err, calls.Load())
			}
		})
	}
}

func TestInterruptedResponsePreservesCorrection(t *testing.T) {
	var calls atomic.Int32
	var corrected string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length"}]}`)
		case 2:
			corrected = string(body)
			fmt.Fprint(w, `{"choices":[{"message":{"content":"partial`)
		case 3:
			if !strings.Contains(corrected, "shorter") || string(body) != corrected {
				t.Errorf("changed request on retry: %s", body)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"done"},"finish_reason":"stop"}]}`)
		}
	}))
	defer s.Close()
	client := Client{HTTP: s.Client(), Config: Config{BaseURL: s.URL, Attempts: 1}}
	var retries []string
	client.OnRetry = func(next int, issue *ResponseError) error {
		retries = append(retries, fmt.Sprintf("%d:%s", next, issue.Code))
		return nil
	}
	reply, err := client.Complete(t.Context(), []Message{{Role: "user", Content: "hello"}}, nil, func(string, string) {})
	if err != nil || reply.Message.Content != "done" || strings.Join(retries, ",") != "2:MODEL_OUTPUT_TRUNCATED,3:MODEL_RESPONSE_INTERRUPTED" {
		t.Fatal(reply, err, retries)
	}
}

func TestInterruptedStreamExhaustion(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"incomplete`)
			return
		}
		writeSSE(w, `{"choices":[{"delta":{"tool_calls":[{"id":"draft","function":{"name":"write","arguments":"{}"}}]}}]}`)
	}))
	defer s.Close()
	client := Client{HTTP: s.Client(), Config: Config{BaseURL: s.URL, Stream: true, Attempts: 3}}
	reply, err := client.Complete(t.Context(), nil, nil, func(string, string) {})
	if !errors.Is(err, io.ErrUnexpectedEOF) || len(reply.Message.Calls) != 0 || calls.Load() != MaxResponseAttempts {
		t.Fatal(reply, err, calls.Load())
	}
}

func TestResponseRetryCancellationAndFilter(t *testing.T) {
	for _, mode := range []string{"cancel", "disconnected", "filtered"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				writeSSE(w, contentEvent("partial"))
				switch mode {
				case "cancel":
					writeSSE(w, `{"choices":[{"finish_reason":"length"}]}`)
				case "filtered":
					writeSSE(w, `{"choices":[{"finish_reason":"content_filter"}]}`)
				}
			}))
			defer s.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			client := Client{HTTP: s.Client(), Config: Config{BaseURL: s.URL, Stream: true, Attempts: 3}}
			client.OnRetry = func(int, *ResponseError) error { cancel(); return ctx.Err() }
			_, err := client.Complete(ctx, nil, nil, func(string, string) {})
			if err == nil || calls.Load() != 1 || mode != "filtered" && !errors.Is(err, context.Canceled) ||
				mode == "filtered" && ctx.Err() != nil {
				t.Fatalf("calls %d error %v", calls.Load(), err)
			}
		})
	}
}
