package mcp

import (
	"bytes"
	"context"
	"fmt"
	"io"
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

// BenchmarkCallOurSide answers calls with a ready text, so that the server weighs as little as possible.
func BenchmarkCallOurSide(b *testing.B) {
	srv := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "bench", Version: "1"}, nil)
	h := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return srv }, &mcpsdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") != "tools/call" {
			h.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		_, id, _ := bytes.Cut(body, []byte(`"id":`))
		id = id[:bytes.IndexAny(id, ",}")]
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"resultType":"complete","content":[{"type":"text","text":"done"}]}}`, id)
	}))
	b.Cleanup(ts.Close)
	c, err := dial(b.Context(), connectSpec{Transport: "http", URL: ts.URL})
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
