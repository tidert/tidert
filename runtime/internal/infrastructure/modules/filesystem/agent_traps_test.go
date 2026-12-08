package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
)

func trapModule(t *testing.T) (*Module, context.Context, string) {
	t.Helper()
	root := t.TempDir()
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workspace": root}); err != nil {
		t.Fatal(err)
	}
	return m, workdir.WithPathPolicy(context.Background(), workdir.NewPolicy(workdir.Options{Root: root, Home: t.TempDir()})), root
}

func within(t *testing.T, name string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never returns: a file left by the agent blocks the daemon", name)
	}
}

func TestTraps_APipeLeftInTheWorkspaceNeverBlocksTheTools(t *testing.T) {
	m, ctx, root := trapModule(t)
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o644); err != nil {
		t.Skip(err)
	}
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("needle\n"), 0o644)
	within(t, "read", func() {
		if r, err := m.read(ctx, mustJSON(map[string]any{"path": "pipe"})); err == nil && r.Success {
			t.Error("a pipe is refused, not read")
		}
	})
	within(t, "glob", func() { m.glob(ctx, mustJSON(map[string]any{"pattern": "**/*"})) })
	within(t, "grep", func() { m.grep(ctx, mustJSON(map[string]any{"pattern": "needle"})) })
}

func TestTraps_LinksToEndlessDevicesAreRefused(t *testing.T) {
	m, ctx, root := trapModule(t)
	os.Symlink("/dev/zero", filepath.Join(root, "zero"))
	within(t, "read", func() {
		if r, err := m.read(ctx, mustJSON(map[string]any{"path": "zero"})); err == nil && r.Success {
			t.Error("a link out of the workspace is refused")
		}
	})
}

func TestTraps_HugeFilesAreNeverLoadedWhole(t *testing.T) {
	m, ctx, root := trapModule(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		f, err := os.Create(filepath.Join(root, n+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		f.Truncate(1 << 30)
		f.Close()
	}
	start := time.Now()
	m.glob(ctx, mustJSON(map[string]any{"pattern": "**/*"}))
	if time.Since(start) > 2*time.Second {
		t.Fatalf("listing 4 GB of files must not read them: %s", time.Since(start))
	}
}
