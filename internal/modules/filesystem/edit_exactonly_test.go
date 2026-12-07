package filesystem

import "testing"

// A whitespace-off old_string that only the indentation-tolerant fuzzy pass can
// match. On a structured file (exactOnly) it must fail loudly and leave the
// content untouched, never be reindented into place and silently corrupt the
// nesting; on a plain file the fuzzy fallback still applies.
func TestApplyEdit_ExactOnly_SkipsFuzzyForStructured(t *testing.T) {
	content := "tools:\n  modules:\n    filesystem: {}\n"
	// Same lines, wrong leading indentation - no exact match, only fuzzy.
	oldStr := "modules:\n  filesystem: {}\n"
	newStr := "modules:\n  filesystem: {}\n  bash: {}\n"

	// exactOnly (YAML/JSON): must NOT fuzzy-apply.
	if _, n, _, err := applyEdit(content, oldStr, newStr, false, true); err == nil {
		t.Fatalf("exactOnly: expected a not-found error, got a %d-replacement success (fuzzy corrupted a structured file)", n)
	}

	// Not structured: the fuzzy fallback still works as before.
	if _, n, _, err := applyEdit(content, oldStr, newStr, false, false); err != nil || n == 0 {
		t.Fatalf("non-structured: expected fuzzy success, got n=%d err=%v", n, err)
	}
}

func TestIsStructuredEditPath(t *testing.T) {
	for _, p := range []string{"app.yaml", "a/b.yml", "scene.json", "APP.YAML"} {
		if !isStructuredEditPath(p) {
			t.Errorf("%q should be structured", p)
		}
	}
	for _, p := range []string{"prompts/system.md", "readme.txt", "main.go", "noext"} {
		if isStructuredEditPath(p) {
			t.Errorf("%q should not be structured", p)
		}
	}
}
