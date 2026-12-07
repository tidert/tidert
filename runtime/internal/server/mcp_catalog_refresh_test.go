package server

import (
	"context"
	"testing"
	"time"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

func TestMCPCatalog_RefreshesStaleToolsInTheBackgroundAndReportsTheChange(t *testing.T) {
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
	changed := make(chan string, 1)
	mc.onChange = func(appID string) { changed <- appID }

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
	select {
	case app := <-changed:
		if app != "app1" {
			t.Fatalf("change reported for %q", app)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the new tool was never reported")
	}
	if got := len(mc.forApp("app1", "")); got != 2 {
		t.Fatalf("after the refresh: %d actions, want 2", got)
	}
}
