package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// An unscoped workdir grep/glob (no `mount` param) must auto-extend across every
// declared mount, and each mount hit must carry a mount:<name>/ prefix so the
// agent can tell it apart from a workdir hit and read it back by that path. The
// mount name is discovered generically - the tool never hardcodes it.
func TestAutoExtend_GrepAndGlob_TagMountHits(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.txt"), []byte("alpha in the workdir\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "doc.md"), []byte("alpha in the mount\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	// grep, no mount param → workdir + mount, mount hit tagged.
	r, err := m.grep(ctx, mustJSON(map[string]any{"pattern": "alpha", "output_mode": "files_with_matches"}))
	if err != nil {
		t.Fatalf("grep: %v", err)
	}
	data, _ := r.Data.(map[string]any)
	files, _ := data["files"].([]string)
	if !hasStr(files, "main.txt") {
		t.Fatalf("grep should still find the workdir hit; got %v", files)
	}
	if !hasStr(files, "mount:knowledge/doc.md") {
		t.Fatalf("grep should auto-extend to the mount with a mount:knowledge/ prefix; got %v", files)
	}
	if s, _ := data["mounts_searched"].([]string); !hasStr(s, "knowledge") {
		t.Fatalf("grep result should record mounts_searched; got %v", data["mounts_searched"])
	}

	// glob, no mount param → same.
	g, err := m.glob(ctx, mustJSON(map[string]any{"pattern": "**/*", "tree": false}))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	gf := globFiles(g)
	if !hasStr(gf, "main.txt") || !hasStr(gf, "mount:knowledge/doc.md") {
		t.Fatalf("glob should return workdir + mount:knowledge/ tagged files; got %v", gf)
	}
}

func hasStr(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}
