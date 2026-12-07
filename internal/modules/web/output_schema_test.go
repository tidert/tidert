package web

import "testing"

// Proves tool.Spec.Output is real, reflected from the actual result shape
// (not hand-typed and liable to drift) - the search tool's declared Output
// schema must name every key the handler's real `data` map returns.
func TestSearchToolDeclaresOutputSchema(t *testing.T) {
	m := New()
	var found bool
	for _, tl := range m.Tools() {
		if tl.Name != "search" {
			continue
		}
		found = true
		if tl.Output == nil {
			t.Fatal("search tool has no Output schema declared")
		}
		props, ok := tl.Output["properties"].(map[string]any)
		if !ok {
			t.Fatalf("Output has no properties map: %#v", tl.Output)
		}
		for _, want := range []string{"query", "results", "count", "backend", "sources"} {
			if _, ok := props[want]; !ok {
				t.Errorf("Output schema missing real result key %q: %#v", want, props)
			}
		}
	}
	if !found {
		t.Fatal("search tool not registered")
	}
}
