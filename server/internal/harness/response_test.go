package harness

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
)

// Exercise the same model selection, history and event storage as JAgent.
func responseFixture(t *testing.T, stream bool, handler http.HandlerFunc) (*authFixture, job) {
	t.Helper()
	provider := httptest.NewServer(handler)
	t.Cleanup(provider.Close)
	client := model.Client{Config: model.Config{BaseURL: provider.URL, Model: "fixture", Stream: stream, Window: 128000, Attempts: 1}, HTTP: provider.Client()}
	f := newAuthFixtureWithModel(t, client)
	ctx := t.Context()
	if err := f.s.ensurePrimaryAgent(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	var chat string
	if err := f.db.QueryRow("SELECT id FROM harness_conversations WHERE agent=$1", primaryAgentID).Scan(&chat); err != nil {
		t.Fatal(err)
	}
	j, err := f.s.enqueueRun(ctx, "local", submission{Run: "test", Session: chat, Messages: []input{{Role: "user", Content: "check the file"}}}, primaryAgentID, nil)
	if err != nil {
		t.Fatal(err)
	}
	return f, j
}

func TestCorrectRejectedStreamBeforeDispatch(t *testing.T) {
	var requests atomic.Int32
	f, j := responseFixture(t, true, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []model.Message }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(jsonString(req.Messages), "private-data") {
			t.Error("rejected response sent back to the model")
		}
		last := req.Messages[len(req.Messages)-1]
		reason := "tool_calls"
		call := model.Call{ID: "read", Function: model.Function{Name: "tool_output", Arguments: `{"outputId":"private-data"}`}}
		calls := []model.Call{call}
		switch requests.Add(1) {
		case 1:
			reason = "length" // The call parses, but the batch is incomplete.
		case 2:
			if last.Role != "system" || !strings.Contains(messageText(last), "shorter") {
				t.Error("missing truncation feedback")
			}
			call.ID, call.Function.Arguments = "other", `{"outputId":"private-data`
			calls = append(calls, call)
		case 3:
			if last.Role != "system" || !strings.Contains(messageText(last), "JSON object") || strings.Contains(jsonString(req.Messages), "Give a shorter answer") {
				t.Error("expected only the current correction")
			}
			reason, calls = "stop", nil
		default:
			t.Error("unexpected model request")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		delta := obj{"tool_calls": calls}
		if reason == "stop" {
			delta = obj{"content": "done"}
		}
		fmt.Fprintf(w, "data: %s\n\n", jsonString(obj{"choices": []obj{{"delta": delta}}}))
		fmt.Fprintf(w, "data: {\"choices\":[{\"finish_reason\":%q}]}\n\n", reason)
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"completion_tokens\":32}}\n\ndata: [DONE]\n\n")
	})
	res, err := f.s.advance("local", j, j.Request.Messages)
	if err != nil || res.Status != "COMPLETED" || res.Answer != "done" || requests.Load() != 3 {
		t.Fatalf("response %+v, requests %d, error %v", res, requests.Load(), err)
	}
	events, _, err := f.s.events(t.Context(), "local", j.Request.Session, j.Request.Run, 0)
	if err != nil || strings.Contains(jsonString(events), "private-data") {
		t.Fatal("invalid event history", err)
	}
	var retries []obj
	var usage obj
	for _, event := range events {
		switch event.Type {
		case "context_usage":
			usage = event.Payload
		case "model_retry":
			retries = append(retries, event.Payload)
		case "tool_execution_start", "agent_requires_action", "agent_error":
			t.Fatal("rejected batch was dispatched", event.Type)
		}
	}
	if usage["model"] != "fixture" || asInt(usage["contextWindowTokens"]) != 128000 || asInt(usage["outputTokens"]) != 32 {
		t.Fatal("context usage does not match the configured model and provider report", usage)
	}
	if len(retries) != 2 || retries[0]["code"] != "MODEL_OUTPUT_TRUNCATED" || retries[0]["finishReason"] != "length" ||
		retries[1]["code"] != "INVALID_TOOL_JSON" || asInt(retries[1]["jsonOffset"]) == 0 {
		t.Fatal(retries)
	}
	for i, retry := range retries {
		if asInt(retry["nextAttempt"]) != int64(i+2) || asInt(retry["maxAttempts"]) != 3 || retry["resetOutput"] != true ||
			retry["toolName"] != "tool_output" || asInt(retry["outputTokens"]) != 32 || asInt(retry["argumentBytes"]) == 0 {
			t.Fatal(retry)
		}
	}
}

func TestFailedCorrectionKeepsPreviousToolResult(t *testing.T) {
	var requests atomic.Int32
	f, j := responseFixture(t, false, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []model.Message }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		args := `{"outputId":"missing"}`
		if requests.Add(1) > 1 {
			if !strings.Contains(jsonString(req.Messages), `"tool_call_id":"one"`) {
				t.Error("lost the prior tool result")
			}
			args = `["private-data"]`
		}
		msg := model.Message{Role: "assistant", Calls: []model.Call{{ID: "one", Function: model.Function{Name: "tool_output", Arguments: args}}}}
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": msg, "finish_reason": "tool_calls"}}})
	})
	_, err := f.s.advance("local", j, j.Request.Messages)
	if err == nil || problemFor(err).Code != "INVALID_TOOL_ARGUMENT_TYPE" || requests.Load() != 4 {
		t.Fatalf("requests %d error %v", requests.Load(), err)
	}
	events, _, err := f.s.events(t.Context(), "local", j.Request.Session, j.Request.Run, 0)
	if err != nil || strings.Contains(jsonString(events), "private-data") {
		t.Fatal("invalid event history", err)
	}
	counts := map[string]int{}
	for _, e := range events {
		counts[e.Type]++
	}
	if counts["model_retry"] != 2 || counts["tool_execution_start"] != 1 || counts["tool_execution_end"] != 1 {
		t.Fatal(counts)
	}
	failed := events[len(events)-2].Payload["message"].(obj)
	if failed["stopReason"] != "failed" || failed["metadata"].(obj)["code"] != "INVALID_TOOL_ARGUMENT_TYPE" ||
		events[len(events)-1].Payload["status"] != "failed" {
		t.Fatal(failed)
	}
}

func TestInterruptedStreamKeepsCompletedTool(t *testing.T) {
	var requests atomic.Int32
	f, j := responseFixture(t, true, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []model.Message }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		n := requests.Add(1)
		if n == 1 {
			call := model.Call{ID: "schedule", Type: "function", Function: model.Function{
				Name: "schedules", Arguments: `{"action":"create","task":{"title":"Export","prompt":"Export as CSV","cron":"0 9 * * *","enabled":false}}`,
			}}
			msg := model.Message{Role: "assistant", Calls: []model.Call{call}}
			json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": msg, "finish_reason": "tool_calls"}}})
			return
		}
		history := jsonString(req.Messages)
		if strings.Count(history, `"tool_call_id":"schedule"`) != 1 || strings.Contains(history, "discarded fragment") {
			t.Error("expected one completed tool result and no interrupted response in the retry")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 2 {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"discarded fragment"}}]}`, "\n\n")
			return // Lost connection before the finish reason or [DONE].
		}
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"scheduled"},"finish_reason":"stop"}]}`, "\n\ndata: [DONE]\n\n")
	})
	res, err := f.s.advance("local", j, j.Request.Messages)
	if err != nil || res.Status != "COMPLETED" || res.Answer != "scheduled" || requests.Load() != 3 {
		t.Fatalf("response %+v, requests %d, error %v", res, requests.Load(), err)
	}
	var schedules, partial int
	err = f.db.QueryRow(`SELECT (SELECT COUNT(*) FROM harness_schedules WHERE title='Export'),
		(SELECT COUNT(*) FROM harness_messages WHERE run=$1 AND body LIKE '%discarded fragment%')`, j.Request.Run).Scan(&schedules, &partial)
	if err != nil || schedules != 1 || partial != 0 {
		t.Fatalf("schedules %d, partial messages %d, error %v", schedules, partial, err)
	}
	events, _, err := f.s.events(t.Context(), "local", j.Request.Session, j.Request.Run, 0)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, e := range events {
		counts[e.Type]++
		if e.Type == "model_retry" && (e.Payload["resetOutput"] != true || e.Payload["code"] != "MODEL_RESPONSE_INTERRUPTED") {
			t.Fatal("retry must clear partial output", e.Payload)
		}
	}
	if counts["model_retry"] != 1 || counts["tool_execution_start"] != 1 || counts["tool_execution_end"] != 1 {
		t.Fatal(counts)
	}
}
