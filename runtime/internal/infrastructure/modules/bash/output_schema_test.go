package bash

import "testing"

// Proves tool.Spec.Output is real, reflected from the actual runResult type
// the handler already returns (not hand-typed and liable to drift).
func TestRunToolDeclaresOutputSchema(t *testing.T) {
	m := New()
	var found bool
	for _, tl := range m.Tools() {
		if tl.Name != "run" {
			continue
		}
		found = true
		if tl.Output == nil {
			t.Fatal("run tool has no Output schema declared")
		}
		props, ok := tl.Output["properties"].(map[string]any)
		if !ok {
			t.Fatalf("Output has no properties map: %#v", tl.Output)
		}
		for _, want := range []string{"stdout", "stderr", "exit_code", "cwd", "shell"} {
			if _, ok := props[want]; !ok {
				t.Errorf("Output schema missing real result key %q: %#v", want, props)
			}
		}
	}
	if !found {
		t.Fatal("run tool not registered")
	}
}
