//go:build mcpintegration

package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestProbeCallTool_CutsOffStuckTool guards against the same SDK
// context-cancellation limitation already fixed for the saved-app runtime
// path (see mcp_timeout_integration_test.go) recurring in the Studio's
// "Try it" probe-call path: a plain context.WithTimeout around c.callTool
// does not reliably unblock when the server never responds, so ProbeCallTool
// must use callWithDeadline like everything else that calls into the SDK.
func TestProbeCallTool_CutsOffStuckTool(t *testing.T) {
	httpSrv := httptest.NewServer(mcpsdk.NewStreamableHTTPHandler(
		func(*http.Request) *mcpsdk.Server { return newSlowServer(20 * time.Second) },
		&mcpsdk.StreamableHTTPOptions{JSONResponse: true},
	))
	defer httpSrv.Close()

	start := time.Now()
	res := ProbeCallTool(context.Background(), ProbeCallInput{
		ProbeInput: ProbeInput{Transport: "streamable_http", URL: httpSrv.URL},
		Tool:       "slow_tool",
		ToolArgs:   map[string]any{"seconds": 20},
	})
	elapsed := time.Since(start)

	t.Logf("res.DurationMS=%d wall-clock elapsed=%s", res.DurationMS, elapsed)
	if res.OK {
		t.Fatalf("expected the call to fail with a timeout, got success: %+v", res)
	}
	// The caller (the HTTP handler, ultimately the Studio's "Try it" button)
	// only sees res once ProbeCallTool actually returns - res.DurationMS
	// alone isn't enough proof; closeConn must not block the return past
	// capTimeout even though the orphaned goroutine is still stuck.
	if elapsed > capTimeout+3*time.Second {
		t.Fatalf("ProbeCallTool call did not RETURN within capTimeout (%s): wall-clock elapsed=%s (res.DurationMS=%dms) against a 20s sleep", capTimeout, elapsed, res.DurationMS)
	}
	if res.DurationMS > (capTimeout + 3*time.Second).Milliseconds() {
		t.Fatalf("ProbeCallTool did not cut off at capTimeout (%s): res.DurationMS=%dms against a 20s sleep", capTimeout, res.DurationMS)
	}
}
