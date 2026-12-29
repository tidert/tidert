package mcp

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/tidert/tidert/runtime/internal/domain/tool"
	pkgmodule "github.com/tidert/tidert/runtime/pkg/module"
)

func TestPerUserAuth_DoesNotDialColdWithoutToken(t *testing.T) {
	var dials atomic.Int32
	m := New()
	m.pool.dialFn = func(context.Context, connectSpec) (mcpConn, error) {
		dials.Add(1)
		return &fakeConn{tools: toolList("issues")}, nil
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	servers := map[string]any{
		"linear": map[string]any{
			"transport": "streamable_http",
			"url":       "https://mcp.linear.app/mcp",
			"auth":      map[string]any{"type": "oauth2"},
		},
		"github": map[string]any{
			"transport": "streamable_http",
			"url":       "https://api.githubcopilot.com/mcp/",
			"auth":      map[string]any{"type": "host_token"},
		},
	}

	// 1. Daemon/app Init without user token must NOT dial per-user OAuth/host_token servers.
	if err := m.Init(context.Background(), map[string]any{"servers": servers}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if got := dials.Load(); got != 0 {
		t.Fatalf("Init dialed %d per-user servers without credentials, want 0", got)
	}

	// 2. Cold turn LiveTools with no connected OAuth/host token must NOT dial 401 endpoints.
	coldCtx := callCtx("paul", "", "", servers)
	if tools := m.LiveTools(coldCtx); len(tools) != 0 {
		t.Fatalf("expected 0 tools without token, got %d", len(tools))
	}
	if got := dials.Load(); got != 0 {
		t.Fatalf("cold LiveTools dialed %d unauthenticated per-user servers, want 0", got)
	}

	// 3. Once the user connects a token for linear, LiveTools dials linear and surfaces its tools.
	authedCtx := tool.WithIdentity(context.Background(), tool.Identity{UserID: "paul", AppID: "tidecode", ModuleID: "mcp"})
	authedCtx = pkgmodule.WithModuleConfig(authedCtx, map[string]any{"servers": servers})
	authedCtx = pkgmodule.WithListingAuth(authedCtx, map[string]pkgmodule.AuthContext{
		"linear": {Token: "lin_oauth_tok", TokenType: "Bearer"},
	})
	tools := m.LiveTools(authedCtx)
	if len(tools) != 1 || tools[0].Name != "mcp_linear__issues" {
		t.Fatalf("expected linear tool once token is connected, got %+v", tools)
	}
	if got := dials.Load(); got != 1 {
		t.Fatalf("expected exactly 1 dial (linear only, github skipped), got %d", got)
	}
}
