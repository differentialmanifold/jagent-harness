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

func TestStatelessHTTPAndPagination(t *testing.T) {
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
		meta, _ := req.Params["_meta"].(map[string]any)
		if r.Header.Get("Mcp-Session-Id") != "" || r.Header.Get("MCP-Protocol-Version") != Version || r.Header.Get("Mcp-Method") != req.Method || meta["io.modelcontextprotocol/protocolVersion"] != Version || meta["io.modelcontextprotocol/clientCapabilities"] == nil {
			t.Error("missing stateless metadata")
		}
		var result any
		switch req.Method {
		case "tools/list":
			name := "first"
			page := map[string]any{"resultType": "complete"}
			if req.Params["cursor"] == nil {
				page["nextCursor"] = "next"
			} else {
				name = "second"
			}
			page["tools"] = []map[string]any{{"name": name, "inputSchema": map[string]any{"type": "object"}}}
			result = page
		case "tools/call":
			if req.Params["name"] != "second" || r.Header.Get("Mcp-Name") != "second" {
				t.Error("wrong tool")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"resultType\":\"complete\",\"content\":[{\"type\":\"text\",\"text\":\"verified\"}]}}\n\n", req.ID)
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
	if err != nil || v != Version || len(tools) != 2 {
		t.Fatalf("discover %s %v %v", v, tools, err)
	}
	result, err := c.Call(context.Background(), "second", map[string]any{})
	if err != nil || !strings.Contains(string(result), "verified") {
		t.Fatalf("call %s %v", result, err)
	}
}

func TestToolCacheExpires(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ID int }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete","tools":[{"name":"tool%d","inputSchema":{"type":"object"}}]}}`, req.ID, req.ID)
	}))
	defer server.Close()
	c := New(Config{URL: server.URL, Connect: 5, Timeout: 5})
	for _, want := range []string{"tool1", "tool1", "tool2"} {
		if want == "tool2" {
			c.expires = time.Now().Add(-time.Second)
			if c.KnownTools() != nil {
				t.Fatal("expired tools still advertised")
			}
		}
		_, tools, err := c.Discover(t.Context())
		if err != nil || len(tools) != 1 || tools[0].Name != want {
			t.Fatal(want, tools, err)
		}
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
		fmt.Fprint(w, "data: {\"id\":1,\"result\":{\"resultType\":\"complete\"}}\n\n")
	}))
	defer server.Close()
	client := New(Config{URL: server.URL, Connect: 2, Timeout: 1})
	if _, err := client.exchange(t.Context(), "tools/list", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentCallsAndMirroredHeaders(t *testing.T) {
	arrived := make(chan struct{}, 2)
	both := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     uint64
			Method string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Method == "tools/list" {
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete","tools":[
			 {"name":"lookup","inputSchema":{"type":"object","properties":{"params":{"type":"object","properties":{
			 "region":{"type":"string","x-mcp-header":"Region"},"count":{"type":"integer","x-mcp-header":"Count"}}}}}},
			 {"name":"invalid","inputSchema":{"type":"object","anyOf":[{"type":"string","x-mcp-header":"Invalid"}]}},
			 {"name":"duplicate","inputSchema":{"type":"object","properties":{"x":{"type":"string","x-mcp-header":"Token"},"y":{"type":"string","x-mcp-header":"token"}}}}
			]}}`, req.ID)
			return
		}
		if r.Header.Get("Mcp-Name") != "lookup" || r.Header.Get("Mcp-Param-Region") != "=?base64?YQo=?=" || r.Header.Get("Mcp-Param-Count") != "2" {
			t.Errorf("unexpected headers: %v", r.Header)
		}
		arrived <- struct{}{}
		select {
		case <-both:
		case <-r.Context().Done():
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete","content":[]}}`, req.ID)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c := New(Config{URL: server.URL, Connect: 2, Timeout: 5})
	_, tools, err := c.Discover(ctx)
	if err != nil || len(tools) != 1 || tools[0].Name != "lookup" {
		t.Fatal(tools, err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := c.Call(ctx, "lookup", map[string]any{"params": map[string]any{"region": "a\n", "count": float64(2)}})
			results <- err
		}()
	}
	for range 2 {
		select {
		case <-arrived:
		case <-ctx.Done():
			t.Fatal("tool calls did not run concurrently")
		}
	}
	close(both)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
}
