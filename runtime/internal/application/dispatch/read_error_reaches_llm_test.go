package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/fluxrt/fluxrt/runtime/internal/application/adapter"
	"github.com/fluxrt/fluxrt/runtime/internal/application/dispatch"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

func TestReadError_ReachesLLM(t *testing.T) {
	const errMsg = `path "C:\x\buggy.go" must be relative to the workspace`

	bus := &fakeBus{defaultResult: tool.Result{Success: false, Error: errMsg}}
	a := dispatch.NewBusAdapter(bus)

	out := a.Dispatch(context.Background(), agentrun.ToolInvocation{
		Name: "filesystem.read",
		Args: map[string]any{"path": `C:\x\buggy.go`},
	})
	if out.Status != "errored" {
		t.Fatalf("dispatch: status = %q, want errored", out.Status)
	}
	if !strings.Contains(out.Error, "must be relative to the workspace") {
		t.Fatalf("dispatch SWALLOWED the error: ToolOutcome.Error = %q", out.Error)
	}

	msgs := []sessionstore.Message{{
		Role: "tool",
		Parts: []sessionstore.MessagePart{{
			Type: sessionstore.PartTypeToolResult,
			ToolResult: &sessionstore.ToolResultSpec{
				ToolCallID: "call-1",
				Error:      out.Error,
			},
		}},
	}}

	llmMsgs := adapter.MessagesToLLM(context.Background(), msgs, adapter.Options{})
	if len(llmMsgs) != 1 {
		t.Fatalf("adapter: got %d messages, want 1 (orphan dropped?)", len(llmMsgs))
	}

	got := llmMsgs[0]
	seen := got.Content
	for _, p := range got.Parts {
		seen += p.Text
	}
	if !strings.Contains(seen, "must be relative to the workspace") {
		t.Fatalf("BUG CONFIRMED — the model does NOT receive the read error. content=%q", seen)
	}
	t.Logf("PROVEN : the model receives the read error verbatim → %q", seen)
}
