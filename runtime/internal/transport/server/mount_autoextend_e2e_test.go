package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/workdir"
	"github.com/tidert/tidert/runtime/internal/domain/tool"
	fsmod "github.com/tidert/tidert/runtime/internal/infrastructure/modules/filesystem"
)

// End-to-end through the REAL server wiring: the exact resolveMounts +
// NewPolicy the daemon uses for a live session, then the real filesystem module
// dispatched via Invoke. Proves that a mount declared the way an app declares it
// (tools.modules.filesystem.config.mounts) is auto-searched by an unscoped grep,
// with hits tagged mount:<name>/ so their origin is unambiguous - no mount name
// hardcoded anywhere, and a workdir with no mounts is unaffected.
func TestE2E_MountAutoExtend_GrepFindsDocsWithoutMountParam(t *testing.T) {
	workdirRoot := t.TempDir()
	bundleDir := t.TempDir()

	// Workdir has one file; the mounted "docs" folder has the term the agent
	// is really after - exactly the case that used to come back empty.
	if err := os.WriteFile(filepath.Join(workdirRoot, "app.yaml"), []byte("app:\n  app_id: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refDir := filepath.Join(bundleDir, "reference")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(refDir, "hooks.md"), []byte("# Hooks\nA hook runs on an event.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Real server resolution of the app's declared mounts.
	config := map[string]any{
		"mounts": []any{
			map[string]any{"name": "docs", "path": "reference"},
		},
	}
	mounts := sessionPathPolicies{}.resolveMounts(context.Background(), "app", bundleDir, config)
	if len(mounts) != 1 || mounts[0].name != "docs" {
		t.Fatalf("resolveMounts should return the declared mount, got %#v", mounts)
	}
	if mounts[0].path != filepath.Join(bundleDir, "reference") {
		t.Fatalf("mount path = %q, want %q", mounts[0].path, filepath.Join(bundleDir, "reference"))
	}

	// Build the PathPolicy the same way PathPolicyFor does for a live session.
	aliases := map[string]string{"mount:" + mounts[0].name: mounts[0].path}
	pol := workdir.NewPolicy(workdir.Options{
		Root:         workdirRoot,
		AllowedExtra: []string{mounts[0].path},
		Aliases:      aliases,
		ReadOnly:     []string{mounts[0].path},
	})
	if names := pol.MountNames(); len(names) != 1 || names[0] != "docs" {
		t.Fatalf("MountNames should surface the mount generically, got %v", names)
	}

	ctx := workdir.WithPathPolicy(context.Background(), pol)
	ctx = tool.WithIdentity(ctx, tool.Identity{SessionID: "s", AppID: "app", UserID: "u"})

	m := fsmod.New()
	if err := m.Init(context.Background(), map[string]any{"workspace": workdirRoot}); err != nil {
		t.Fatalf("init: %v", err)
	}

	// The real tool dispatch, no mount param - must reach into the mount.
	res, err := m.Invoke(ctx, "grep", mustJSONBytes(t, map[string]any{
		"pattern":     "hook",
		"output_mode": "files_with_matches",
	}))
	if err != nil || !res.Success {
		t.Fatalf("grep invoke: err=%v success=%v", err, res.Success)
	}
	data, _ := res.Data.(map[string]any)
	files, _ := data["files"].([]string)
	found := false
	for _, f := range files {
		if f == "mount:docs/hooks.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("unscoped grep must auto-extend into the mount and tag it mount:docs/; got files=%v", files)
	}
	if note, _ := data["mounts_note"].(string); !strings.Contains(note, "mount:") {
		t.Fatalf("result should carry a note explaining the mount: prefix, got %q", note)
	}
}

// End-to-end for the edit-tool hardening: through the real Invoke dispatch, a
// whitespace-off old_string on a .yaml must FAIL (with a re-read hint) and leave
// the file byte-for-byte intact - never fuzzy-reindent into place and corrupt
// the nesting (which is what produced duplicated/broken YAML).
func TestE2E_EditExactOnly_YamlNearMissFailsClean(t *testing.T) {
	root := t.TempDir()
	yamlPath := filepath.Join(root, "app.yaml")
	original := "tools:\n  modules:\n    filesystem: {}\n"
	if err := os.WriteFile(yamlPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	pol := workdir.NewPolicy(workdir.Options{Root: root})
	ctx := workdir.WithPathPolicy(context.Background(), pol)
	ctx = tool.WithIdentity(ctx, tool.Identity{SessionID: "s", AppID: "app", UserID: "u"})

	m := fsmod.New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}

	// Indentation-off old_string: only the fuzzy fallback could place it.
	res, _ := m.Invoke(ctx, "edit", mustJSONBytes(t, map[string]any{
		"path":       "app.yaml",
		"old_string": "modules:\n  filesystem: {}",
		"new_string": "modules:\n  filesystem: {}\n  bash: {}",
	}))
	if res.Success {
		t.Fatal("a near-match edit on YAML must fail, not fuzzy-apply and corrupt structure")
	}
	after, err := os.ReadFile(yamlPath)
	if err != nil || string(after) != original {
		t.Fatalf("YAML must be untouched after a failed edit; got %q err=%v", string(after), err)
	}

	// A plain-text file with the same near-miss still enjoys the fuzzy fallback.
	txtPath := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(txtPath, []byte("tools:\n  modules:\n    filesystem: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	txtRes, _ := m.Invoke(ctx, "edit", mustJSONBytes(t, map[string]any{
		"path":       "notes.txt",
		"old_string": "modules:\n  filesystem: {}",
		"new_string": "modules:\n  filesystem: {}\n  bash: {}",
	}))
	if !txtRes.Success {
		t.Fatalf("non-structured file should still accept the fuzzy edit; got %v", txtRes.Error)
	}
}

func mustJSONBytes(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
