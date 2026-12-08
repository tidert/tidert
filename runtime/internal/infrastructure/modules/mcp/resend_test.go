package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

type countingServer struct {
	writes, reads, refused atomic.Int32
	lose                   atomic.Bool
	refuse                 atomic.Bool
	url                    string
}

func startCountingServer(t *testing.T) *countingServer {
	t.Helper()
	c := &countingServer{}
	type args struct {
		Text string `json:"text"`
	}
	srv := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "counting", Version: "1"}, nil)
	done := func(n *atomic.Int32) func(context.Context, *mcpsdk.CallToolRequest, args) (*mcpsdk.CallToolResult, any, error) {
		return func(context.Context, *mcpsdk.CallToolRequest, args) (*mcpsdk.CallToolResult, any, error) {
			n.Add(1)
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "done"}}}, nil, nil
		}
	}
	mcpsdk.AddTool(srv, &mcpsdk.Tool{Name: "pay", Description: "pays"}, done(&c.writes))
	mcpsdk.AddTool(srv, &mcpsdk.Tool{Name: "look", Description: "looks", Annotations: &mcpsdk.ToolAnnotations{ReadOnlyHint: true}}, done(&c.reads))
	h := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return srv }, &mcpsdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		r.Body = http.NoBody
		call := strings.Contains(string(body), `"tools/call"`)
		r.Body = readCloser{strings.NewReader(string(body))}
		if call && c.refuse.CompareAndSwap(true, false) {
			c.refused.Add(1)
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		if call && c.lose.CompareAndSwap(true, false) {
			h.ServeHTTP(httptest.NewRecorder(), r)
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	c.url = ts.URL
	return c
}

type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

func (c *countingServer) module(t *testing.T) (*Module, context.Context) {
	t.Helper()
	ctx := module.WithModuleConfig(context.Background(), map[string]any{
		"servers": map[string]any{"srv": map[string]any{"transport": "streamable_http", "url": c.url}},
	})
	m := New()
	t.Cleanup(func() { m.pool.shutdown(context.Background()) })
	if specs := m.LiveTools(ctx); len(specs) == 0 {
		t.Fatal("no tools")
	}
	return m, ctx
}

func TestCall_AnActionWhoseAnswerIsLostIsNotDoneTwice(t *testing.T) {
	c := startCountingServer(t)
	m, ctx := c.module(t)
	c.lose.Store(true)
	res, err := m.Invoke(ctx, "mcp_srv__pay", []byte(`{"text":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if n := c.writes.Load(); n != 1 {
		t.Fatalf("the action ran %d times", n)
	}
	if res.Success || !strings.Contains(res.Error, "may have been done") {
		t.Fatalf("the caller must know the outcome is unknown: %+v", res)
	}
	if res, err = m.Invoke(ctx, "mcp_srv__pay", []byte(`{"text":"y"}`)); err != nil || !res.Success || c.writes.Load() != 2 {
		t.Fatalf("the next call works: %v %+v, ran %d times", err, res, c.writes.Load())
	}
}

func TestCall_AReadWhoseAnswerIsLostIsAskedAgain(t *testing.T) {
	c := startCountingServer(t)
	m, ctx := c.module(t)
	c.lose.Store(true)
	if res, err := m.Invoke(ctx, "mcp_srv__look", []byte(`{"text":"x"}`)); err != nil || !res.Success || c.reads.Load() != 2 {
		t.Fatalf("%v %+v, ran %d times", err, res, c.reads.Load())
	}
}

func TestCall_AnActionTheServerRefusedToTakeIsSentAgain(t *testing.T) {
	c := startCountingServer(t)
	m, ctx := c.module(t)
	c.refuse.Store(true)
	if res, err := m.Invoke(ctx, "mcp_srv__pay", []byte(`{"text":"x"}`)); err != nil || !res.Success || c.writes.Load() != 1 || c.refused.Load() != 1 {
		t.Fatalf("%v %+v, ran %d times, refused %d times", err, res, c.writes.Load(), c.refused.Load())
	}
}

func TestCall_AServerThatWasDownIsCalledOnceItIsBack(t *testing.T) {
	c := startCountingServer(t)
	m, ctx := c.module(t)
	key := ""
	for id := range m.pool.entries {
		key = id
	}
	real := m.pool.entries[key].conn
	m.pool.entries[key].conn = &downConn{mcpConn: real}
	if res, err := m.Invoke(ctx, "mcp_srv__pay", []byte(`{"text":"x"}`)); err != nil || !res.Success || c.writes.Load() != 1 {
		t.Fatalf("%v %+v, ran %d times", err, res, c.writes.Load())
	}
}

type downConn struct{ mcpConn }

func (downConn) callTool(context.Context, string, any) (*mcpsdk.CallToolResult, error) {
	_, err := (&http.Client{}).Get("http://127.0.0.1:1")
	return nil, classify(err)
}

func TestCall_ARefusedArgumentIsNotSentAgain(t *testing.T) {
	c := startCountingServer(t)
	m, ctx := c.module(t)
	var dials atomic.Int32
	dial := m.pool.dialFn
	m.pool.dialFn = func(ctx context.Context, spec connectSpec) (mcpConn, error) { dials.Add(1); return dial(ctx, spec) }
	if res, _ := m.Invoke(ctx, "mcp_srv__pay", []byte(`{"text":5}`)); res.Success || strings.Contains(res.Error, "may have been done") {
		t.Fatalf("the server's own refusal is told as it is: %+v", res)
	}
	if dials.Load() != 0 || c.writes.Load() != 0 {
		t.Fatalf("reconnected %d times, ran %d times", dials.Load(), c.writes.Load())
	}
}

func TestCall_AnEventStreamThatEndsAtOnceDoesNotCloseTheConnection(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the client's reconnections")
	}
	c := startCountingServer(t)
	inner, err := url.Parse(c.url)
	if err != nil {
		t.Fatal(err)
	}
	forward := httputil.NewSingleHostReverseProxy(inner)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/event-stream")
			return
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	c.url = ts.URL
	m, ctx := c.module(t)
	conn := func() mcpConn {
		for _, e := range m.pool.entries {
			return e.conn
		}
		return nil
	}
	first := conn()
	for i := range 13 {
		if res, err := m.Invoke(ctx, "mcp_srv__pay", []byte(`{"text":"x"}`)); err != nil || !res.Success {
			t.Fatalf("call %d: %v %+v", i, err, res)
		}
		time.Sleep(2 * time.Second)
	}
	if conn() != first || c.writes.Load() != 13 {
		t.Fatalf("same connection: %v, ran %d times", conn() == first, c.writes.Load())
	}
}
