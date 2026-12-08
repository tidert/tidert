package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

// mountCtx builds a session context with a primary read-write root plus one
// named, read-only mount - the shape a real session gets once
// internal/transport/server/workdir_source.go resolves tools.modules.filesystem.
// config.mounts (see resolveMounts).
func mountCtx(root, mountDir, mountName, home string) context.Context {
	pp := workdir.NewPolicy(workdir.Options{
		Root:         root,
		AllowedExtra: []string{mountDir},
		Aliases:      map[string]string{"mount:" + mountName: mountDir},
		ReadOnly:     []string{mountDir},
		Home:         home,
	})
	ctx := workdir.WithPathPolicy(context.Background(), pp)
	return tool.WithIdentity(ctx, tool.Identity{SessionID: "s", AppID: "app", UserID: "u"})
}

func TestMountRead_AliasAddressesMountFile(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(mountDir, "guide.md"), []byte("hello from the mount\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	r, _, err := m.readBody(ctx, "mount:knowledge/guide.md", readParams{})
	if err != nil {
		t.Fatalf("read via mount alias: %v", err)
	}
	if want := "hello from the mount"; !contains(r, want) {
		t.Fatalf("expected content %q in %q", want, r)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

func TestMountGlob_ScopedToMountOnly(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workdir-file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "notes.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	r, err := m.glob(ctx, mustJSON(map[string]any{"pattern": "**/*", "tree": false, "mount": "knowledge"}))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	files := globFiles(r)
	if len(files) != 1 || files[0] != "mount:knowledge/notes.md" {
		t.Fatalf("expected exactly [mount:knowledge/notes.md], a path read can open, got %v", files)
	}
}

func TestMountGlob_UnknownMountNameErrors(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	r, err := m.glob(ctx, mustJSON(map[string]any{"pattern": "**/*", "mount": "does-not-exist"}))
	if err == nil || r.Success {
		t.Fatal("an unknown mount name must error, not silently search the workdir")
	}
}

func TestMountGrep_ScopedToMountOnly(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workdir-secret.txt"), []byte("TOPSECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "doc.md"), []byte("TOPSECRET in the mount"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	r, err := m.grep(ctx, mustJSON(map[string]any{"pattern": "TOPSECRET", "mount": "knowledge", "output_mode": "files_with_matches"}))
	if err != nil {
		t.Fatalf("grep: %v", err)
	}
	data, ok := r.Data.(map[string]any)
	if !ok {
		t.Fatalf("unexpected data shape: %#v", r.Data)
	}
	files, _ := data["files"].([]string)
	if len(files) != 1 || files[0] != "mount:knowledge/doc.md" {
		t.Fatalf("expected exactly [mount:knowledge/doc.md], a path read can open, got %v (data=%#v)", files, data)
	}
}

func TestMountWrite_ReadOnlyRejected(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(mountDir, "guide.md"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	if r, _ := m.write(ctx, mustJSON(map[string]any{"path": "mount:knowledge/guide.md", "content": "overwritten"})); r.Success {
		t.Fatal("write into a read-only mount must be rejected")
	}
	b, err := os.ReadFile(filepath.Join(mountDir, "guide.md"))
	if err != nil || string(b) != "original" {
		t.Fatalf("mount file must be unchanged, got %q err=%v", b, err)
	}
}

func TestMountEdit_ReadOnlyRejected(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(mountDir, "guide.md"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	if r, _ := m.edit(ctx, mustJSON(map[string]any{"path": "mount:knowledge/guide.md", "old_string": "original", "new_string": "changed"})); r.Success {
		t.Fatal("edit into a read-only mount must be rejected")
	}
}

func TestMountDelete_ReadOnlyRejected(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(mountDir, "guide.md"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	if r, _ := m.delete(ctx, mustJSON(map[string]any{"path": "mount:knowledge/guide.md"})); r.Success {
		t.Fatal("delete inside a read-only mount must be rejected")
	}
	if _, err := os.Stat(filepath.Join(mountDir, "guide.md")); err != nil {
		t.Fatalf("mount file must still exist: %v", err)
	}
}

func TestMountWrite_PrimaryWorkdirStillWritable(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	if r, err := m.write(ctx, mustJSON(map[string]any{"path": "note.txt", "content": "fine"})); err != nil || !r.Success {
		t.Fatalf("write to the primary workdir must still work with a read-only mount configured: err=%v res=%v", err, r.Error)
	}
}

func TestMountPath_EscapeRejected(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	if r, err := m.grep(ctx, mustJSON(map[string]any{"pattern": "x", "mount": "knowledge", "path": "../../../etc/passwd"})); err == nil || r.Success {
		t.Fatal("a path escaping the mount via .. must be rejected")
	}
}

func TestMountGlob_SymlinkEscapeNotFollowed(t *testing.T) {
	root := t.TempDir()
	mountDir := t.TempDir()
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("TOPSECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(mountDir, "escape")); err != nil {
		t.Skipf("symlinks unavailable on this host: %v", err)
	}
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	ctx := mountCtx(root, mountDir, "knowledge", home)

	r, err := m.glob(ctx, mustJSON(map[string]any{"pattern": "escape/*", "tree": false, "mount": "knowledge"}))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if files := globFiles(r); len(files) != 0 {
		t.Fatalf("glob followed a symlink out of the mount: %v", files)
	}
	_ = runtime.GOOS
}

func TestNoMounts_BehaviorUnchanged(t *testing.T) {
	// Regression guard: a session with NO mounts configured at all must
	// behave byte-for-byte like before this feature existed - no read-only
	// rejection anywhere, glob/grep with no `mount` param work exactly as
	// they always have.
	root := t.TempDir()
	home := t.TempDir()
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	pp := workdir.NewPolicy(workdir.Options{Root: root, Home: home})
	ctx := workdir.WithPathPolicy(context.Background(), pp)
	ctx = tool.WithIdentity(ctx, tool.Identity{SessionID: "s", AppID: "app", UserID: "u"})

	if r, err := m.write(ctx, mustJSON(map[string]any{"path": "a.txt", "content": "x"})); err != nil || !r.Success {
		t.Fatalf("write: err=%v res=%v", err, r.Error)
	}
	if r, err := m.edit(ctx, mustJSON(map[string]any{"path": "a.txt", "old_string": "x", "new_string": "y"})); err != nil || !r.Success {
		t.Fatalf("edit: err=%v res=%v", err, r.Error)
	}
	if r, err := m.glob(ctx, mustJSON(map[string]any{"pattern": "*.txt", "tree": false})); err != nil || !r.Success {
		t.Fatalf("glob: err=%v res=%v", err, r.Error)
	}
	if r, err := m.delete(ctx, mustJSON(map[string]any{"path": "a.txt"})); err != nil || !r.Success {
		t.Fatalf("delete: err=%v res=%v", err, r.Error)
	}
}
