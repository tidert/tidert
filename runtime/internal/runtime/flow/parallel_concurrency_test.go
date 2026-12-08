package flow

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestParallel_BranchesRunConcurrently(t *testing.T) {
	h := newHarness()
	const branchSleep = 150 * time.Millisecond
	h.agentFn = func(ctx context.Context, spec AgentSpec) (AgentResult, error) {
		select {
		case <-time.After(branchSleep):
		case <-ctx.Done():
		}
		return AgentResult{Status: "completed", Content: "agent:" + spec.AgentID}, nil
	}

	flow := &schema.FlowConfig{
		Entry:         "gather",
		MaxIterations: 10,
		Nodes: []schema.FlowNode{
			{
				ID:   "gather",
				Type: "parallel",
				Branches: []schema.FlowBranch{
					{To: "a"}, {To: "b"}, {To: "c"}, {To: "d"},
				},
				Routes: []schema.FlowRoute{dflt("end")},
			},
			{ID: "a", Type: "agent", Agent: "assistant", Routes: []schema.FlowRoute{dflt("end")}},
			{ID: "b", Type: "agent", Agent: "assistant", Routes: []schema.FlowRoute{dflt("end")}},
			{ID: "c", Type: "agent", Agent: "assistant", Routes: []schema.FlowRoute{dflt("end")}},
			{ID: "d", Type: "agent", Agent: "assistant", Routes: []schema.FlowRoute{dflt("end")}},
		},
	}

	start := time.Now()
	_, err := h.run(t, flow)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	t.Logf("4 branches x %s each, wall clock: %s", branchSleep, elapsed)
	if elapsed >= 4*branchSleep {
		t.Fatalf("branches ran sequentially: took %s, expected close to %s (one branch), not %s (all four)", elapsed, branchSleep, 4*branchSleep)
	}
}
