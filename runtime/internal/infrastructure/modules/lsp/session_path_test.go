package lsp

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/workdir"
)

func TestSessionPath_FilesResolveInTheSessionAndNeverOutsideIt(t *testing.T) {
	root := t.TempDir()
	ctx := workdir.WithPathPolicy(context.Background(), workdir.NewPolicy(workdir.Options{Root: root, Home: root}))
	got, err := sessionPath(ctx, "Projets/Boulangerie/src/App.tsx")
	if err != nil || got != filepath.Join(root, "Projets", "Boulangerie", "src", "App.tsx") {
		t.Fatalf("a relative path lives in the session workdir: %q %v", got, err)
	}
	for _, bad := range []string{"/etc/passwd", "../../etc/passwd", "Projets/../../outside.ts"} {
		if _, err := sessionPath(ctx, bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	if got, err := sessionPath(context.Background(), "src/App.tsx"); err != nil || got != "src/App.tsx" {
		t.Fatalf("without a session the path is left as given: %q %v", got, err)
	}
}
