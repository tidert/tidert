package dispatch_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/fluxrt/fluxrt/runtime/internal/application/dispatch"
	"github.com/fluxrt/fluxrt/runtime/internal/application/toolmw"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

type fakeSource struct{ p agentrun.ToolPipeline }

func (s fakeSource) PipelineFor(_, _ string) agentrun.ToolPipeline { return s.p }

func TestBusAdapter_OnionRunsAndIsolatesBySession(t *testing.T) {
	bus := &fakeBus{defaultResult: tool.Result{Success: true, Data: "ok"}}
	pipe := toolmw.Build([]map[string]any{{"dedup": map[string]any{"window_seconds": 60.0}}}, toolmw.Deps{}, nil)
	if pipe == nil {
		t.Fatal("expected a dedup pipeline")
	}
	a := &dispatch.BusAdapter{Bus: bus, Pipelines: fakeSource{p: pipe}}

	call := agentrun.ToolInvocation{
		Name: "mod.do", Args: map[string]any{"x": 1},
		AppID: "app", SessionID: "sessA", UserID: "u", AgentID: "main",
	}
	a.Dispatch(context.Background(), call)
	a.Dispatch(context.Background(), call)
	if got := atomic.LoadInt64(&bus.callCount); got != 1 {
		t.Fatalf("dedup must collapse the repeat in the same session, bus hit %d times", got)
	}

	call.SessionID = "sessB"
	a.Dispatch(context.Background(), call)
	if got := atomic.LoadInt64(&bus.callCount); got != 2 {
		t.Fatalf("a different session must run its own call (isolation), bus hit %d times", got)
	}

	bus.mu.Lock()
	last := bus.calls[len(bus.calls)-1]
	bus.mu.Unlock()
	id, ok := tool.IdentityFromContext(last.Ctx)
	if !ok || id.SessionID != "sessB" || id.ModuleID != "mod" || id.ToolName != "do" || id.AppID != "app" {
		t.Errorf("identity must reach the bus ctx, got %+v ok=%v", id, ok)
	}
}

func TestBusAdapter_NoPipelineFastPath(t *testing.T) {
	bus := &fakeBus{defaultResult: tool.Result{Success: true, Data: "ok"}}
	a := &dispatch.BusAdapter{Bus: bus, Pipelines: fakeSource{p: nil}}

	out := a.Dispatch(context.Background(), agentrun.ToolInvocation{
		Name: "mod.do", Args: map[string]any{"x": 1}, AppID: "app", SessionID: "s", UserID: "u",
	})
	if out.Status != "completed" {
		t.Fatalf("expected completed, got %q (%s)", out.Status, out.Error)
	}
	if got := atomic.LoadInt64(&bus.callCount); got != 1 {
		t.Fatalf("fast path must reach the bus exactly once, got %d", got)
	}
	bus.mu.Lock()
	last := bus.calls[len(bus.calls)-1]
	bus.mu.Unlock()
	if id, ok := tool.IdentityFromContext(last.Ctx); !ok || id.SessionID != "s" {
		t.Errorf("identity must be attached even on the fast path, got %+v ok=%v", id, ok)
	}
}
