package injection

import "testing"

func TestWait_IsOffered(t *testing.T) {
	// An agent WITH tools (hasTools=true) in discovery mode must be offered wait
	// (alongside background_run). builtinsForMode returns unsanitized FQNs.
	got := false
	for _, s := range builtinsForMode(ModeDiscovery, true, false) {
		if s.Name == "context_builder.wait" {
			got = true
		}
	}
	if !got {
		t.Fatal("wait must be offered in the discovery tool set")
	}

	// An agent with NO tools gets nothing (unchanged behaviour).
	if len(builtinsForMode(ModeDiscovery, false, false)) != 0 {
		t.Fatal("no tools → no builtins")
	}
}
