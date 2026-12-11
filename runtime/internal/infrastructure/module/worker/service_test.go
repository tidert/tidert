package worker

import (
	"context"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/module/service"
	pkgmodule "github.com/tidert/tidert/runtime/pkg/module"
)

func TestInvokeContext_GivesTheModuleWhatTheHostSent(t *testing.T) {
	ctx := invokeContext(context.Background(), &service.InvokeRequest{
		ModuleID: "mcp", ToolName: "srv__write", CallID: "call-1",
		ClientContext: map[string]any{"turn_id": "t1"}, ApprovalCard: true,
	})
	if !pkgmodule.ApprovalCardAsked(ctx) {
		t.Fatal("an approval card ask must reach the module, or it runs the real call before anyone approves")
	}
	if pkgmodule.CallID(ctx) != "call-1" || pkgmodule.ClientContext(ctx)["turn_id"] != "t1" {
		t.Fatalf("call id and client context lost: %q %v", pkgmodule.CallID(ctx), pkgmodule.ClientContext(ctx))
	}
	if pkgmodule.ApprovalCardAsked(invokeContext(context.Background(), &service.InvokeRequest{ModuleID: "mcp"})) {
		t.Fatal("a plain call must not ask for a card")
	}
}
