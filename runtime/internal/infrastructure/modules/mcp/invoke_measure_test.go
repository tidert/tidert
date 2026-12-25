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

// BenchmarkList20ToolsAmong2000Users lists one user's tools while 2000 others are connected.
func BenchmarkList20ToolsAmong2000Users(b *testing.B) {
	m := New()
	names := make([]string, 20)
	for i := range names {
		names[i] = fmt.Sprintf("tool_%02d", i)
	}
	m.pool.dialFn = func(context.Context, connectSpec) (mcpConn, error) { return &fakeConn{tools: toolList(names...)}, nil }
	servers := map[string]any{"web": map[string]any{"transport": "streamable_http", "url": "https://x"}}
	for i := range 2000 {
		m.LiveTools(callCtx(fmt.Sprintf("u%d", i), "", "", servers))
	}
	ctx := callCtx("u7", "", "", servers)
	for b.Loop() {
		if len(m.LiveTools(ctx)) != 20 {
			b.Fatal("tools")
		}
	}
}

// BenchmarkNewTokenPerMessage lists the tools of a user whose site signs a new token for each message.
func BenchmarkNewTokenPerMessage(b *testing.B) {
	srv := echoServer()
	ts := httptest.NewServer(statelessHandler(srv))
	m := New()
	b.Cleanup(func() { m.pool.shutdown(context.Background()); ts.CloseClientConnections(); ts.Close() })
	i := 0
	for b.Loop() {
		i++
		if len(listAs(m, "ada", fmt.Sprintf("tok-%d", i), userServer(ts.URL))) == 0 {
			b.Fatal("no tools")
		}
	}
}
