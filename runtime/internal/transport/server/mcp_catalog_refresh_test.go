package server

import (
	"context"
	"testing"
	"time"

	domainmodule "github.com/tidert/tidert/runtime/internal/domain/module"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
	"github.com/tidert/tidert/runtime/pkg/module"
)

func waitForActions(t *testing.T, mc *mcpCatalog, user string, want int) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); len(mc.forApp("app1", user)) != want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("after the refresh: %d actions, want %d", len(mc.forApp("app1", user)), want)
		}
	}
}

func TestMCPCatalog_RefreshesStaleToolsInTheBackground(t *testing.T) {
	fm := &fakeMCPModule{fakeModule: newFakeModule("mcp"), live: []tool.Spec{{Name: "mcp_acme__get_order", RiskLevel: tool.RiskLow}}}
	reg := module.NewRegistry()
	if err := reg.Register(func() domainmodule.Module { return fm }); err != nil {
		t.Fatal(err)
	}
	if err := reg.Start(context.Background(), "mcp"); err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(1_000_000, 0)
	mc := newMCPCatalog(reg, mcpAppMgr("app1"), nil, nil)
	mc.now = func() time.Time { return clock }

	if got := len(mc.forApp("app1", "")); got != 1 {
		t.Fatalf("first read: %d actions, want 1", got)
	}
	fm.live = []tool.Spec{{Name: "mcp_acme__get_order", RiskLevel: tool.RiskLow}, {Name: "mcp_acme__delete_order", RiskLevel: tool.RiskHigh}}
	if got := len(mc.forApp("app1", "")); got != 1 {
		t.Fatalf("a fresh entry was refetched: %d actions", got)
	}

	clock = clock.Add(mcpCatalogFresh)
	if got := len(mc.forApp("app1", "")); got != 1 {
		t.Fatalf("a stale entry must be served at once while it refreshes: %d actions", got)
	}
	waitForActions(t, mc, "", 2)
}

// 2026-12-03 in production: 138 calls to one MCP tool in a turn were refused with « tool spec unavailable … (cannot
// assess risk_level) ». A refresh had found the server unreachable, stored an empty list over the good one, and every
// call of its tools was refused although the agent was still offered them.
func TestMCPCatalog_AServerThatDoesNotAnswerKeepsItsLastTools(t *testing.T) {
	fm := &fakeMCPModule{fakeModule: newFakeModule("mcp"), live: []tool.Spec{{Name: "mcp_acme__get_order", RiskLevel: tool.RiskLow}}}
	reg := module.NewRegistry()
	if err := reg.Register(func() domainmodule.Module { return fm }); err != nil {
		t.Fatal(err)
	}
	if err := reg.Start(context.Background(), "mcp"); err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(1_000_000, 0)
	mc := newMCPCatalog(reg, mcpAppMgr("app1"), nil, nil)
	mc.now = func() time.Time { return clock }
	mc.forApp("app1", "u1")

	fm.live = nil // the server does not answer the listing
	clock = clock.Add(mcpCatalogFresh)
	mc.refresh("app1", "u1", "app1\x00u1")
	if s := mc.lookupSpec("app1", "u1", "mcp_acme", "get_order"); s == nil {
		t.Fatal("one listing the server did not answer removed its tools: every call to them is refused")
	}

	clock = clock.Add(mcpKeepUnreachable + time.Minute) // still unreachable long after: its tools go
	mc.refresh("app1", "u1", "app1\x00u1")
	if s := mc.lookupSpec("app1", "u1", "mcp_acme", "get_order"); s != nil {
		t.Fatal("a server unreachable for long keeps its tools forever")
	}
}

func TestMCPCatalog_AToolMissingFromTheCacheIsLookedUpAgain(t *testing.T) {
	fm := &fakeMCPModule{fakeModule: newFakeModule("mcp")} // first listing: the server does not answer
	reg := module.NewRegistry()
	if err := reg.Register(func() domainmodule.Module { return fm }); err != nil {
		t.Fatal(err)
	}
	if err := reg.Start(context.Background(), "mcp"); err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(1_000_000, 0)
	mc := newMCPCatalog(reg, mcpAppMgr("app1"), nil, nil)
	mc.now = func() time.Time { return clock }
	mc.forApp("app1", "u1")

	fm.live = []tool.Spec{{Name: "mcp_acme__get_order", RiskLevel: tool.RiskLow}} // it answers again
	clock = clock.Add(mcpRelistAfter)
	if s := mc.lookupSpec("app1", "u1", "mcp_acme", "get_order"); s == nil {
		t.Fatal("a call to a tool the cache lacks waits up to two minutes for the background refresh, refused each time")
	}
}

func TestMCPCatalog_AnAnnouncedChangeIsReadAtOnce(t *testing.T) {
	fm := &fakeMCPModule{fakeModule: newFakeModule("mcp"), live: []tool.Spec{{Name: "mcp_acme__get_order", RiskLevel: tool.RiskLow}}}
	reg := module.NewRegistry()
	if err := reg.Register(func() domainmodule.Module { return fm }); err != nil {
		t.Fatal(err)
	}
	if err := reg.Start(context.Background(), "mcp"); err != nil {
		t.Fatal(err)
	}
	mc := newMCPCatalog(reg, mcpAppMgr("app1"), nil, nil)

	mc.toolsChanged("app1", "nobody")
	mc.forApp("app1", "ada")
	fm.live = []tool.Spec{{Name: "mcp_acme__get_order", RiskLevel: tool.RiskLow}, {Name: "mcp_acme__refund", RiskLevel: tool.RiskHigh}}
	mc.toolsChanged("app1", "ada")
	waitForActions(t, mc, "ada", 2)
}
