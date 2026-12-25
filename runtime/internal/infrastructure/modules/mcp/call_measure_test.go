package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func benchServer(b *testing.B, stateless bool) connectSpec {
	srv := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "bench", Version: "1"}, nil)
	mcpsdk.AddTool(srv, &mcpsdk.Tool{Name: "look", Description: "looks"},
		func(context.Context, *mcpsdk.CallToolRequest, struct{}) (*mcpsdk.CallToolResult, any, error) {
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "done"}}}, nil, nil
		})
	h := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return srv }, &mcpsdk.StreamableHTTPOptions{Stateless: stateless, JSONResponse: true})
	ts := httptest.NewServer(h)
	b.Cleanup(ts.Close)
	return connectSpec{Transport: "http", URL: ts.URL}
}

func benchCall(b *testing.B, stateless bool) {
	c, err := dial(b.Context(), benchServer(b, stateless))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = c.close() })
	for b.Loop() {
		if _, err := c.callTool(b.Context(), "look", map[string]any{}); err != nil {
			b.Fatal(err)
		}
	}
}

func benchConnect(b *testing.B, stateless bool) {
	spec := benchServer(b, stateless)
	for b.Loop() {
		c, err := dial(b.Context(), spec)
		if err != nil {
			b.Fatal(err)
		}
		_ = c.close()
	}
}

func BenchmarkCallStateless(b *testing.B)    { benchCall(b, true) }
func BenchmarkCallSession(b *testing.B)      { benchCall(b, false) }
func BenchmarkConnectStateless(b *testing.B) { benchConnect(b, true) }
func BenchmarkConnectSession(b *testing.B)   { benchConnect(b, false) }
