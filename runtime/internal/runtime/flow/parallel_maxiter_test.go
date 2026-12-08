package flow

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

// A parallel branch's own cycle must count against the flow's outer
// max_iterations like every other node visit does - execParallel used to
// hand each branch set a brand new runState instead of sharing the
// caller's, so a cycle inside a branch got its own fresh budget every time
// the parallel node ran regardless of how much of the outer cap the rest
// of the path had already spent.
func TestParallel_BranchCycleRespectsOuterMaxIterations(t *testing.T) {
	h := newHarness()
	flow := &schema.FlowConfig{
		Entry:         "gather",
		MaxIterations: 3,
		Nodes: []schema.FlowNode{
			{
				ID:   "gather",
				Type: "parallel",
				Branches: []schema.FlowBranch{
					{To: "loopy"},
				},
				Routes: []schema.FlowRoute{dflt("end")},
			},
			{
				ID:     "loopy",
				Type:   "decision",
				Expr:   "'x'",
				Routes: []schema.FlowRoute{dflt("loopy")},
			},
		},
	}
	_, err := h.run(t, flow)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	completed := 0
	for _, e := range h.sink.byType(sessionstore.EventFlowNodeEnd) {
		if e.Flow != nil && e.Flow.Status == "completed" {
			completed++
		}
	}
	t.Logf("completed node executions: %d (outer max_iterations=%d)", completed, flow.MaxIterations)
	if completed > int(flow.MaxIterations) {
		t.Fatalf("branch cycle overshot outer max_iterations=%d: %d node executions actually ran", flow.MaxIterations, completed)
	}
	var capped bool
	for _, e := range h.sink.byType(sessionstore.EventFlowNodeEnd) {
		if e.Flow != nil && e.Flow.Status == "max_iterations" {
			capped = true
		}
	}
	if !capped {
		t.Fatal("expected a max_iterations event once the shared budget ran out inside the branch")
	}
}
