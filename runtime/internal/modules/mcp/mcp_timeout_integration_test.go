//go:build mcpintegration

package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type slowArgs struct {
	Seconds float64 `json:"seconds"`
}

func newSlowServer(sleepFor time.Duration) *mcpsdk.Server {
	srv := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "slow-test", Version: "v1"}, nil)
	mcpsdk.AddTool(srv, &mcpsdk.Tool{Name: "slow_tool", Description: "sleeps before responding"},
		func(_ context.Context, _ *mcpsdk.CallToolRequest, _ slowArgs) (*mcpsdk.CallToolResult, any, error) {
			time.Sleep(sleepFor)
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "woke up"}}}, nil, nil
		})
	return srv
}

// TestTimeout_ConfiguredServerTimeoutCutsOffSlowCall guards against the
// regression where a tool call on an already-connected MCP server had no
// deadline at all: serverCallTimeout only fed the initial dial, so a stuck
// or slow tool blocked forever regardless of the configured `timeout`.
func TestTimeout_ConfiguredServerTimeoutCutsOffSlowCall(t *testing.T) {
	httpSrv := httptest.NewServer(mcpsdk.NewStreamableHTTPHandler(
		func(*http.Request) *mcpsdk.Server { return newSlowServer(5 * time.Second) },
		&mcpsdk.StreamableHTTPOptions{JSONResponse: true},
	))
	defer httpSrv.Close()

	ctx := module.WithModuleConfig(context.Background(), map[string]any{
		"servers": map[string]any{
			"srv": map[string]any{"transport": "streamable_http", "url": httpSrv.URL, "timeout": 1},
		},
	})
	m := New()
	defer m.pool.shutdown(context.Background())

	if specs := m.LiveTools(ctx); len(specs) == 0 {
		t.Fatal("no tools materialized")
	}

	start := time.Now()
	res, err := m.Invoke(ctx, "mcp_srv__slow_tool", []byte(`{"seconds":5}`))
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("Invoke returned a hard error (expected a tool.Result carrying the timeout): %v", err)
	}
	if res.Success {
		t.Fatalf("expected the call to fail with a timeout, got success: %+v", res)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("call was not cut off at the configured 1s timeout: took %s (server sleeps 5s)", elapsed)
	}
	if elapsed < 900*time.Millisecond {
		t.Fatalf("call returned suspiciously fast (%s) - timeout may not be the configured 1s", elapsed)
	}
}

// TestTimeout_FastCallUnderTimeoutSucceeds guards against an overcorrection
// (e.g. the deadline firing too early) alongside the cutoff test above.
func TestTimeout_FastCallUnderTimeoutSucceeds(t *testing.T) {
	httpSrv := httptest.NewServer(mcpsdk.NewStreamableHTTPHandler(
		func(*http.Request) *mcpsdk.Server { return newSlowServer(200 * time.Millisecond) },
		&mcpsdk.StreamableHTTPOptions{JSONResponse: true},
	))
	defer httpSrv.Close()

	ctx := module.WithModuleConfig(context.Background(), map[string]any{
		"servers": map[string]any{
			"srv": map[string]any{"transport": "streamable_http", "url": httpSrv.URL, "timeout": 5},
		},
	})
	m := New()
	defer m.pool.shutdown(context.Background())

	if specs := m.LiveTools(ctx); len(specs) == 0 {
		t.Fatal("no tools materialized")
	}

	res, err := m.Invoke(ctx, "mcp_srv__slow_tool", []byte(`{"seconds":0.2}`))
	if err != nil {
		t.Fatalf("Invoke error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success for a call well under the timeout, got %+v", res)
	}
}
