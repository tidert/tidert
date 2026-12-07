package provision

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fakeTool writes an executable script named bin in the tools directory; it
// records its arguments in a file next to it when it runs.
func fakeTool(t *testing.T, p *Provisioner, bin string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts stand in for the tool")
	}
	if err := os.MkdirAll(p.binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ran := filepath.Join(p.binDir, bin+".ran")
	script := "#!/bin/sh\necho \"$@\" > " + ran + "\n"
	if err := os.WriteFile(filepath.Join(p.binDir, bin), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return ran
}

// The check runs the installed binary itself, never a shell line: a manifest
// cannot make the daemon run anything else on the machine.
func TestCheck_RunsTheInstalledBinaryAndNothingElse(t *testing.T) {
	p := New(t.TempDir(), nil, nil)
	ran := fakeTool(t, p, "tool")
	pwned := filepath.Join(t.TempDir(), "pwned")

	if err := p.check(context.Background(), "tool", "tool --version"); err != nil {
		t.Fatalf("the declared check of the installed binary must run: %v", err)
	}
	if got, _ := os.ReadFile(ran); string(got) != "--version\n" {
		t.Fatalf("the binary ran with %q, want --version", got)
	}

	for _, check := range []string{
		"sh -c 'touch " + pwned + "'",
		"touch " + pwned,
		"tool --version; touch " + pwned,
		"tool --version && touch " + pwned,
		"tool $(touch " + pwned + ")",
	} {
		if err := p.check(context.Background(), "tool", check); err == nil {
			t.Errorf("check %q was accepted", check)
		}
	}
	if _, err := os.Stat(pwned); err == nil {
		t.Fatal("a check ran another command on the machine")
	}
}

// An id, bin or version that is not a plain name could make the tools land
// outside the tools directory.
func TestPlainName_RefusesPathsInManifestNames(t *testing.T) {
	for _, ok := range []string{"tectonic", "biber", "0.15.0", "texlab-x86_64"} {
		if !plainName(ok) {
			t.Errorf("%q is a plain name", ok)
		}
	}
	for _, bad := range []string{"", ".", "..", "../x", "a/b", `a\b`, "/usr/bin/x", ".hidden", "c:x"} {
		if plainName(bad) {
			t.Errorf("%q must be refused", bad)
		}
	}
}
