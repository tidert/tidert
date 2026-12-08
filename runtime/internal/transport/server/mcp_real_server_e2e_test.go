package server

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/application/policy"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/mcpservers"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/mcp"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

// Proves "any MCP server" for real: a genuine, unmodified third-party server
// (Anthropic's own MCP reference implementation), installed the exact way an
// end user would via POST /api/mcp/servers, discovered end to end through
// the real bridging fix - no stub, no fake module, a real npx subprocess and
// a real stdio handshake.
func TestMCPRealServerE2E_ReferenceEverythingServer(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real npx subprocess and hits the network")
	}
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "real.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(gdb); err != nil {
		t.Fatal(err)
	}
	store := mcpservers.NewStore(gdb, nil)
	mcp.Setup(store)

	const userID = "real-e2e-user"
	if _, err := store.Install(t.Context(), userID, mcpservers.Spec{
		ServerID:    "everything",
		DisplayName: "Everything (reference server)",
		Transport:   "stdio",
		Command:     "npx",
		Args:        []string{"-y", "@modelcontextprotocol/server-everything", "stdio"},
	}); err != nil {
		t.Fatalf("install real everything server: %v", err)
	}

	reg := module.NewRegistry()
	if err := reg.Register(func() domainmodule.Module { return mcp.New() }); err != nil {
		t.Fatalf("register real mcp module: %v", err)
	}
	if err := reg.Start(context.Background(), "mcp"); err != nil {
		t.Fatalf("start mcp module: %v", err)
	}

	mc := newMCPCatalog(reg, mcpAppMgr("wildcard-app"), nil, store)

	var actions []policy.AvailableAction
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		mc.invalidate("")
		actions = mc.forApp("wildcard-app", userID)
		if len(actions) > 0 {
			break
		}
		time.Sleep(1 * time.Second)
	}

	if len(actions) == 0 {
		t.Fatal("real npx-spawned MCP server never produced any tool - the bridge is not working end-to-end")
	}
	fmt.Println("=== REAL tools discovered from a genuine third-party MCP server (npx @modelcontextprotocol/server-everything) ===")
	foundEcho := false
	for _, a := range actions {
		desc := ""
		if a.Spec != nil {
			desc = a.Spec.Description
		}
		fmt.Printf(" - %s.%s : %s\n", a.Module, a.Action, desc)
		if a.Action == "echo" {
			foundEcho = true
		}
	}
	if !foundEcho {
		t.Fatal("expected the 'echo' tool from the reference server, not found - discovery is incomplete")
	}
}
