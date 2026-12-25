package mcp

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tidert/tidert/runtime/pkg/module"
)

// BenchmarkInvoke300Tools calls the last tool of a server that has 300, as the agent does.
func BenchmarkInvoke300Tools(b *testing.B) {
	srv := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "bench", Version: "1"}, nil)
	for i := range 300 {
		mcpsdk.AddTool(srv, &mcpsdk.Tool{Name: fmt.Sprintf("tool_%03d", i), Description: "looks"},
			func(context.Context, *mcpsdk.CallToolRequest, struct{}) (*mcpsdk.CallToolResult, any, error) {
				return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "done"}}}, nil, nil
			})
	}
	ts := httptest.NewServer(statelessHandler(srv))
	m := New()
	b.Cleanup(func() { m.pool.shutdown(context.Background()); ts.CloseClientConnections(); ts.Close() })
	ctx := module.WithModuleConfig(b.Context(), map[string]any{"servers": map[string]any{"shop": map[string]any{"transport": "http", "url": ts.URL}}})
	m.LiveTools(ctx)
	for b.Loop() {
		if res, err := m.Invoke(ctx, "mcp_shop__tool_299", nil); err != nil || !res.Success {
			b.Fatal(err, res)
		}
	}
}
