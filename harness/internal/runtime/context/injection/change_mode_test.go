package injection

import "testing"

// change_mode is opt-in: it must appear ONLY when canSwitchMode is true, and the
// tool list must be otherwise identical when it's false (no accidental change to
// the default surface).
func TestAssembleToolList_ChangeModeOptIn(t *testing.T) {
	names := func(canSwitch bool) []string {
		specs := assembleToolList(ModeDiscovery, nil, nil, canSwitch)
		out := make([]string, 0, len(specs))
		for _, s := range specs {
			out = append(out, s.Name)
		}
		return out
	}

	off := names(false)
	on := names(true)

	for _, n := range off {
		if n == "context_builder__change_mode" {
			t.Fatal("change_mode must NOT be present when canSwitchMode is false")
		}
	}
	found := false
	for _, n := range on {
		if n == "context_builder__change_mode" {
			found = true
		}
	}
	if !found {
		t.Fatalf("change_mode must be present when canSwitchMode is true; got %v", on)
	}
	// on = off + exactly change_mode
	if len(on) != len(off)+1 {
		t.Fatalf("enabling change_mode must add exactly one tool: off=%v on=%v", off, on)
	}
}
