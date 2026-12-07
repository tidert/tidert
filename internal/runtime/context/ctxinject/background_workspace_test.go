package ctxinject

import (
	"strings"
	"testing"
	"time"
)

func TestBackgroundWorkspaceDirective(t *testing.T) {
	// Registered under its name so a context section can inject it.
	if _, ok := builtins["background_workspace"]; !ok {
		t.Fatal("background_workspace builtin not registered")
	}

	// No workdir → nothing to say.
	if got := biBackgroundWorkspace(Data{}); got != "" {
		t.Fatalf("no workdir must yield empty directive, got %q", got)
	}

	out := biBackgroundWorkspace(Data{
		Session: map[string]any{"workdir": "/tmp/wd"},
		Now:     time.Date(2026, 9, 7, 8, 30, 0, 0, time.UTC),
	})
	// It must name BOTH folders so the agent knows keep-vs-send.
	for _, want := range []string{
		"attachments/2026-09-07_083000",
		"outbox/",
		"fluxrt-directive",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("directive missing %q; got:\n%s", want, out)
		}
	}
}
