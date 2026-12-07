package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func argumentsServer(t *testing.T) (url string, received func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "acme", Version: "1"}, nil)
	srv.AddTool(&mcpsdk.Tool{Name: "list_orders", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "[]"}}}, nil
		})
	h := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return srv }, &mcpsdk.StreamableHTTPOptions{Stateless: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var msg struct {
			Method string `json:"method"`
			Params struct {
				Arguments json.RawMessage `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(body, &msg) == nil && msg.Method == "tools/call" {
			mu.Lock()
			got = append(got, string(msg.Params.Arguments))
			mu.Unlock()
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

func TestCallTool_NoArgumentsIsSentAsAnEmptyObject(t *testing.T) {
	url, received := argumentsServer(t)
	m := New()
	t.Cleanup(func() { m.pool.shutdown(context.Background()) })
	servers := map[string]any{"acme": map[string]any{"transport": "streamable_http", "url": url}}
	ctx := callCtx("anna", "", "", servers)
	for _, params := range [][]byte{nil, []byte(`null`), []byte(`{}`)} {
		res, err := m.Invoke(ctx, "mcp_acme__list_orders", params)
		if err != nil || !res.Success {
			t.Fatalf("call with %q: %+v %v", params, res, err)
		}
	}
	for i, args := range received() {
		if args != "{}" {
			t.Errorf("call %d sent arguments %s, want {}", i, args)
		}
	}
	if n := len(received()); n != 3 {
		t.Fatalf("server got %d calls, want 3", n)
	}
}
