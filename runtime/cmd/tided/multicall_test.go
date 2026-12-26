package main

import (
	"os/exec"

	"github.com/tidert/tidert/runtime/internal/entrypoint/background"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoleOf_TheNameOfTheProgramPicksItsRole(t *testing.T) {
	for _, args := range [][]string{
		{"/opt/tide/tide-worker"},
		{"tide-worker-llm"},
		{"tide-worker-llm.exe"},
		{"./tide-background", "status"},
		{"/opt/tide/tided", "background", "run"},
	} {
		if roleOf(args) == nil {
			t.Errorf("%q: no role", args)
		}
	}
	for _, args := range [][]string{
		nil,
		{"/opt/tide/tided"},
		{"tided", "run"},
		{"tided", "-config", "x.yaml", "background"},
		{"tide-worker-embeddings"},
	} {
		if roleOf(args) != nil {
			t.Errorf("%q: took a role, want the daemon", args)
		}
	}
}

func TestBackgroundService_RegistersTidedWithItsRole(t *testing.T) {
	defer func(f func([]string, background.Self)) { startBackground = f }(startBackground)
	for _, args := range [][]string{
		{"/opt/tide/tide-background", "install"},
		{"/opt/tide/tided", "background", "install"},
	} {
		var gotArgs []string
		var got background.Self
		startBackground = func(a []string, s background.Self) { gotArgs, got = a, s }
		roleOf(args)()
		if len(gotArgs) != 1 || gotArgs[0] != "install" {
			t.Errorf("%q: args %q", args, gotArgs)
		}
		if got.Executable == "" || len(got.Args) != 1 || got.Args[0] != backgroundCommand {
			t.Errorf("%q: the service would run %+v, not tided background", args, got)
		}
	}
}

func TestBinary_EachLinkAnswersAsItsRole(t *testing.T) {
	if testing.Short() {
		t.Skip("builds tided")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "tided")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for role, want := range map[string]string{
		"tide-worker-llm": "worker-llm: bad handshake",
		"tide-worker":     "tide-worker: worker: handshake",
		"tide-background": "status|run)",
	} {
		link := filepath.Join(dir, role)
		if out, err := exec.Command("ln", "-s", "tided", link).CombinedOutput(); err != nil {
			t.Fatalf("link: %v %s", err, out)
		}
		cmd := exec.Command(link, "bogus")
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		out, _ := cmd.CombinedOutput()
		if !strings.Contains(string(out), want) {
			t.Errorf("%s answered %q, want %q", role, out, want)
		}
	}
}
