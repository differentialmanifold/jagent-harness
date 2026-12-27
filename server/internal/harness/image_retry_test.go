package harness

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
)

const testGIF = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=="

func TestImageRetryHistory(t *testing.T) {
	var requests atomic.Int32
	file := upload("notes.txt", "private contents")
	if _, err := file.decode(); err != nil {
		t.Fatal(err)
	}
	f, j := responseFixture(t, true, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
	})
	j.Request.Messages[0].Images = []imageRef{{Name: "original.gif", URL: testGIF}}
	j.Request.Messages[0].Files = []fileRef{file}
	res, err := f.s.advance("local", j, j.Request.Messages)
	if err != nil || res.Answer != "done" || requests.Load() != 2 {
		t.Fatalf("response %+v, error %v", res, err)
	}
	path := "personal/agents/" + primaryAgentID + "/conversations/" + j.Request.Session + "/history"
	code, body := f.bearer(t, "GET", path, "")
	var page struct{ Messages []obj }
	if code != 200 || json.Unmarshal(body, &page) != nil || len(page.Messages) != 4 {
		t.Fatalf("history %d: %s", code, body)
	}
	input, failure, retry, answer := page.Messages[0], page.Messages[1], page.Messages[2], page.Messages[3]
	if !strings.Contains(jsonString(input["files"]), file.ID) || jsonString(retry["files"]) != jsonString(input["files"]) {
		t.Fatal("image retry must retain the file reference")
	}
	if input["contextExcluded"] != true || input["images"] == nil || failure["stopReason"] != "failed" ||
		input["turnId"] != failure["turnId"] || input["turnId"] == retry["turnId"] || retry["turnId"] != answer["turnId"] ||
		retry["content"] != input["content"] || retry["images"] != nil || retry["contextExcluded"] == true || answer["runId"] != input["runId"] {
		t.Fatalf("expected failed input followed by text retry in the same run: %s", body)
	}
	client, err := f.s.selectedModel(t.Context(), "local", "")
	if err != nil {
		t.Fatal(err)
	}
	messages, _, err := f.s.preparedContext(t.Context(), "local", j, "next", "system", nil, client)
	history := jsonString(messages)
	if err != nil || strings.Count(history, file.ID) != 1 || strings.Count(history, "check the file") != 1 || strings.Contains(history, testGIF) ||
		strings.Contains(history, "HTTP 400") || !strings.Contains(history, str(input, "messageId")+":1") {
		t.Fatal("future context must include only the accepted text and original attachment reference", err)
	}
}

func TestImageRetryAcrossRunnerExchanges(t *testing.T) {
	for _, tc := range []struct {
		source string
		status int
	}{{"user", 422}, {"tool", 400}} {
		t.Run(tc.source, func(t *testing.T) {
			var requests atomic.Int32
			f, j := responseFixture(t, tc.source == "user", func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Messages []model.Message }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				n := requests.Add(1)
				body := jsonString(req.Messages)
				if !strings.Contains(body, "check the file") || tc.source == "user" && !strings.Contains(body, "input.gif") {
					t.Error("lost user text or attachment reference")
				}
				if strings.Contains(body, testGIF) {
					if tc.source == "tool" {
						http.Error(w, `{"error":{"code":"context_length_exceeded"}}`, tc.status)
					} else {
						http.Error(w, "private provider detail", tc.status)
					}
					return
				}
				if n > 1 {
					last := req.Messages[len(req.Messages)-1]
					if strings.Contains(body, "image_url") || strings.Contains(body, "private provider detail") ||
						last.Role != "system" || !strings.Contains(messageText(last), fmt.Sprintf("HTTP %d", tc.status)) || !strings.Contains(messageText(last), "omitted") {
						t.Error("expected only references and a safe explanation of the image fallback")
					}
				}
				if n < 3 {
					fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"read","type":"function","function":{"name":"read","arguments":"{}"}}]}}]}`)
					return
				}
				if !strings.Contains(body, "result.gif") || strings.Count(body, "file read") != 1 || strings.Contains(body, "Images from tool results above.") {
					t.Error("expected one tool result without its image message")
				}
				if tc.source == "tool" && !strings.Contains(body, "Do not repeat completed tool operations") {
					t.Error("missing continuation after a tool result")
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
			})
			j.Agent = ""
			j.Request.Tools = []model.Tool{{Name: "read"}}
			if tc.source == "user" {
				j.Request.Messages[0].Images = []imageRef{{Name: "input.gif", URL: testGIF}}
			}
			res, err := f.s.advance("local", j, j.Request.Messages)
			if err != nil || res.Status != "REQUIRES_ACTION" {
				t.Fatalf("first exchange: %+v, %v", res, err)
			}
			res, err = f.s.advance("local", j, []input{{
				Role: "tool", CallID: "read", Status: "SUCCEEDED", Content: "file read", Images: []imageRef{{Name: "result.gif", URL: testGIF}},
			}})
			if err != nil || res.Answer != "done" || requests.Load() != 3 {
				t.Fatalf("second exchange: %+v, %v, requests %d", res, err, requests.Load())
			}
			client, err := f.s.selectedModel(t.Context(), "local", "")
			if err != nil || !client.Config.Images || client.Config.ImageFallback != 0 {
				t.Fatal("fallback changed the model for future runs", err)
			}
			messages, _, err := f.s.preparedContext(t.Context(), "local", j, "next", "system", nil, client)
			history := jsonString(messages)
			if err != nil || strings.Count(history, "check the file") != 1 || strings.Contains(history, "HTTP ") {
				t.Fatalf("expected only accepted text in future context: %s, %v", history, err)
			}
			if tc.source == "tool" && (strings.Contains(history, testGIF) || !strings.Contains(history, "result.gif")) {
				t.Fatal("rejected tool image must remain available by reference only")
			}
		})
	}
}

func TestImageRetryFailure(t *testing.T) {
	for _, tc := range []struct {
		status, requests int
		image            bool
	}{{400, 1, false}, {422, 2, true}, {401, 1, true}, {500, 1, true}} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			var requests atomic.Int32
			f, j := responseFixture(t, false, func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 {
					w.WriteHeader(tc.status)
				} else {
					w.WriteHeader(400)
				}
			})
			if tc.image {
				j.Request.Messages[0].Images = []imageRef{{URL: testGIF}}
			}
			_, err := f.s.advance("local", j, j.Request.Messages)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", tc.status)) || int(requests.Load()) != tc.requests {
				t.Fatalf("requests %d, error %v", requests.Load(), err)
			}
			client, err := f.s.runModel(t.Context(), "local", j.Request.Run)
			if err != nil || !client.Config.Images || client.Config.ImageFallback != 0 {
				t.Fatal("failed retry changed the run", err)
			}
		})
	}
}
