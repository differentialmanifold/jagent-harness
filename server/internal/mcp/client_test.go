package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamableSessionAndPagination(t *testing.T) {
	t.Setenv("JAGENT_MCP_TEST_TOKEN", "fixture")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     uint64
			Method string
			Params map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing configured header")
		}
		if req.Method != "initialize" && (r.Header.Get("Mcp-Session-Id") != "session" || r.Header.Get("MCP-Protocol-Version") != "2025-03-26") {
			t.Error("lost negotiated session")
		}
		var result any
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session")
			result = map[string]any{"protocolVersion": "2025-03-26"}
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			name := "first"
			page := map[string]any{}
			if req.Params["cursor"] == nil {
				page["nextCursor"] = "next"
			} else {
				name = "second"
			}
			page["tools"] = []map[string]any{{"name": name, "inputSchema": map[string]any{"type": "object"}}}
			result = page
		case "tools/call":
			if req.Params["name"] != "second" {
				t.Error("wrong tool")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"verified\"}]}}\n\n", req.ID)
			return
		default:
			t.Errorf("unexpected method %s", req.Method)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer server.Close()
	c := New(Config{URL: server.URL, Connect: 5, Timeout: 5, Headers: map[string]string{"Authorization": "Bearer ${JAGENT_MCP_TEST_TOKEN}"}})
	v, tools, err := c.Discover(context.Background())
	if err != nil || v != "2025-03-26" || len(tools) != 2 {
		t.Fatalf("discover %s %v %v", v, tools, err)
	}
	result, err := c.Call(context.Background(), "second", map[string]any{})
	if err != nil || !strings.Contains(string(result), "verified") {
		t.Fatalf("call %s %v", result, err)
	}
}

func TestMCPKeepsProgressingResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for range 7 {
			fmt.Fprint(w, ": progress\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(200 * time.Millisecond)
		}
		fmt.Fprint(w, "data: {\"id\":1,\"result\":{}}\n\n")
	}))
	defer server.Close()
	client := New(Config{URL: server.URL, Connect: 2, Timeout: 1})
	if _, err := client.exchange(t.Context(), "tools/call", nil, false); err != nil {
		t.Fatal(err)
	}
}
