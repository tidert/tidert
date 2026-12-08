package meta

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
)

type fakeSwitcher struct {
	sw  SwitchedMode
	err error
}

func (f fakeSwitcher) SwitchMode(_ context.Context, _ runtime.ToolInvocation, _, _ string) (SwitchedMode, error) {
	return f.sw, f.err
}

// The change_mode result must hand the agent the new mode's own instructions,
// so it knows how to behave immediately - not wait for the next turn.
func TestHandleChangeMode_ReturnsNewModeInstructions(t *testing.T) {
	m := &MetaDispatcher{ModeSwitch: fakeSwitcher{sw: SwitchedMode{
		ID: "build", Label: "Build", Instructions: "You are in BUILD mode. Implement the plan.",
	}}}
	out := m.handleChangeMode(context.Background(), runtime.ToolInvocation{Args: map[string]any{"mode": "build"}})
	if out.Status == "errored" {
		t.Fatalf("expected success, got error: %v", out.Parts)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(out.Parts[0].Text), &data); err != nil {
		t.Fatalf("result not JSON: %v (%s)", err, out.Parts[0].Text)
	}
	if data["active_mode"] != "build" {
		t.Fatalf("active_mode = %v", data["active_mode"])
	}
	if data["instructions"] != "You are in BUILD mode. Implement the plan." {
		t.Fatalf("instructions not returned: %v", data["instructions"])
	}
}
