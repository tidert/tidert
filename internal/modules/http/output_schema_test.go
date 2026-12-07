package http

import "testing"

// Proves tool.Spec.Output is real, reflected from the actual result shape
// (not hand-typed and liable to drift).
func TestHTTPToolsDeclareOutputSchema(t *testing.T) {
	m := New()
	want := map[string][]string{
		"request":  {"status", "ok", "body", "content_type", "headers", "url"},
		"download": {"path", "path_abs", "saved_to", "bytes", "status", "ok", "content_type", "url", "note"},
		"upload":   {"status", "ok", "body"},
	}
	seen := map[string]bool{}
	for _, tl := range m.Tools() {
		keys, ok := want[tl.Name]
		if !ok {
			continue
		}
		seen[tl.Name] = true
		if tl.Output == nil {
			t.Fatalf("%s: no Output schema declared", tl.Name)
		}
		props, ok := tl.Output["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s: Output has no properties map: %#v", tl.Name, tl.Output)
		}
		for _, k := range keys {
			if _, ok := props[k]; !ok {
				t.Errorf("%s: Output schema missing real result key %q: %#v", tl.Name, k, props)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("tool %q not registered", name)
		}
	}
}
