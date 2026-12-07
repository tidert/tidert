package filesystem

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMultiEdit_StringifiedEditsArray(t *testing.T) {
	m, ctx := hardenModule(t)
	m.write(ctx, mustJSON(map[string]any{"path": "f.txt", "content": "A\nB\n"}))
	editsJSON := `[{"old_string":"A","new_string":"X"},{"old_string":"B","new_string":"Y"}]`
	raw, _ := json.Marshal(map[string]any{"path": "f.txt", "edits": editsJSON})
	r, err := m.multiEdit(ctx, raw)
	if err != nil || !r.Success {
		t.Fatalf("stringified edits: err=%v result=%v", err, r.Error)
	}
	rr, _ := m.read(ctx, mustJSON(map[string]any{"path": "f.txt"}))
	got := strings.ReplaceAll(strings.ReplaceAll(rr.Data.(string), "1\t", ""), "2\t", "")
	if !strings.Contains(got, "X") || !strings.Contains(got, "Y") {
		t.Fatalf("edits not applied from stringified array: %v", rr.Data)
	}
}

// A model reaching for "patch" instead of "edits" (a more common name in
// other tools it's seen) used to error with "edits must not be empty" and
// burn a full round-trip before it noticed and retried with the right key.
func TestMultiEdit_PatchFieldAlias(t *testing.T) {
	m, ctx := hardenModule(t)
	m.write(ctx, mustJSON(map[string]any{"path": "f.txt", "content": "A\nB\n"}))
	raw, _ := json.Marshal(map[string]any{
		"path": "f.txt",
		"patch": []map[string]string{
			{"old_string": "A", "new_string": "X"},
			{"old_string": "B", "new_string": "Y"},
		},
	})
	r, err := m.multiEdit(ctx, raw)
	if err != nil || !r.Success {
		t.Fatalf("patch alias: err=%v result=%v", err, r.Error)
	}
	rr, _ := m.read(ctx, mustJSON(map[string]any{"path": "f.txt"}))
	got := strings.ReplaceAll(strings.ReplaceAll(rr.Data.(string), "1\t", ""), "2\t", "")
	if !strings.Contains(got, "X") || !strings.Contains(got, "Y") {
		t.Fatalf("edits not applied via patch alias: %v", rr.Data)
	}
}

// edits, if present, always wins - patch is only a fallback for when it's
// missing entirely, never something that overrides a real edits param.
func TestMultiEdit_PatchAliasDoesNotOverrideRealEdits(t *testing.T) {
	m, ctx := hardenModule(t)
	m.write(ctx, mustJSON(map[string]any{"path": "f.txt", "content": "A\nB\n"}))
	raw, _ := json.Marshal(map[string]any{
		"path":  "f.txt",
		"edits": []map[string]string{{"old_string": "A", "new_string": "X"}},
		"patch": []map[string]string{{"old_string": "B", "new_string": "Y"}},
	})
	r, err := m.multiEdit(ctx, raw)
	if err != nil || !r.Success {
		t.Fatalf("edits+patch both present: err=%v result=%v", err, r.Error)
	}
	rr, _ := m.read(ctx, mustJSON(map[string]any{"path": "f.txt"}))
	got := rr.Data.(string)
	if !strings.Contains(got, "X") || strings.Contains(got, "Y") {
		t.Fatalf("expected only edits (X) applied, not patch (Y): %v", got)
	}
}
