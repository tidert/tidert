package mode

import (
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

// A read-only mode grants no write tools, but change_mode (a meta-tool) must
// stay allowed - otherwise the agent can never leave that mode.
func TestComputeToolPartition_ChangeModeAlwaysAllowed(t *testing.T) {
	grants := []schema.CapabilityGrant{
		{Module: "filesystem", Tools: []string{"read", "grep"}},
	}
	offered := []string{
		"filesystem.read", "filesystem.write",
		"context_builder.change_mode", "context_builder.ask_user",
	}
	allowed, blocked := ComputeToolPartition(grants, offered)
	if _, ok := allowed["context_builder.change_mode"]; !ok {
		t.Fatal("change_mode must be allowed even in a restrictive mode")
	}
	if _, ok := blocked["context_builder.change_mode"]; ok {
		t.Fatal("change_mode must never be blocked")
	}
	// sanity: the real restriction still works
	if _, ok := blocked["filesystem.write"]; !ok {
		t.Fatal("filesystem.write should be blocked by a read-only grant")
	}
}
