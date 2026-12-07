package filesystem

import "testing"

// Proves tool.Spec.Output is real and reflected from the actual result
// shapes for the structured filesystem tools (read is deliberately skipped:
// its Data is a bare string, not an object).
func TestFilesystemToolsDeclareOutputSchema(t *testing.T) {
	want := map[string][]string{
		"write":      {"path", "bytes", "action"},
		"edit":       {"path", "replacements", "strategy"},
		"multi_edit": {"path", "replacements"},
		"delete":     {"path", "deleted"},
		"glob":       {"count", "truncated"},
		"grep":       {"truncated", "scanned"},
	}
	m := New()
	seen := map[string]bool{}
	for _, tl := range m.Tools() {
		wantKeys, ok := want[tl.Name]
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
		for _, key := range wantKeys {
			if _, ok := props[key]; !ok {
				t.Errorf("%s: Output schema missing real result key %q: %#v", tl.Name, key, props)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("tool %q not registered", name)
		}
	}
}
