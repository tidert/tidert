//go:build windows

package bash

import (
	"context"
	"strings"
	"testing"
	"time"
)

func psShell(t *testing.T) *shell {
	t.Helper()
	kind, path, err := detectShell("powershell")
	if err != nil || kind != "powershell" {
		t.Skip("no PowerShell available")
	}
	sh, err := newShell(kind, path, t.TempDir(), buildEnv(nil), 1<<20, nil)
	if err != nil {
		t.Fatalf("newShell(powershell, nil): %v", err)
	}
	t.Cleanup(sh.close)
	return sh
}

func testModulePS(t *testing.T) *Module {
	t.Helper()
	t.Skip("PowerShell backend removed; the bash tool uses the built-in Go interpreter")
	m := New()
	if err := m.Init(context.Background(), map[string]any{"workdir": t.TempDir(), "shell": "powershell"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if m.path == "" || m.kind != "powershell" {
		t.Skip("no PowerShell available")
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	return m
}

func TestPowerShell_PersistsStateAndExitCode(t *testing.T) {
	sh := psShell(t)

	run(t, sh, "$Probe = 42", 15*time.Second)
	res := run(t, sh, "Write-Output \"P=$Probe\"", 15*time.Second)
	if !strings.Contains(res.Stdout, "P=42") {
		t.Fatalf("PowerShell state did not persist: %q", res.Stdout)
	}

	res = run(t, sh, "cmd /c exit 5", 15*time.Second)
	if res.ExitCode != 5 {
		t.Fatalf("native exit code wrong: got %d want 5 (stdout=%q)", res.ExitCode, res.Stdout)
	}

	res = run(t, sh, "Write-Output ok", 15*time.Second)
	if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) != "ok" {
		t.Fatalf("success path wrong: exit=%d stdout=%q", res.ExitCode, res.Stdout)
	}
}

func TestPowerShell_PersistsCwd(t *testing.T) {
	sh := psShell(t)
	run(t, sh, "New-Item -ItemType Directory -Force psproj | Out-Null; Set-Location psproj", 15*time.Second)
	res := run(t, sh, "Split-Path -Leaf $PWD.Path", 15*time.Second)
	if strings.TrimSpace(res.Stdout) != "psproj" {
		t.Fatalf("cwd did not persist: stdout=%q cwd=%q", res.Stdout, res.Cwd)
	}
}

func TestPowerShell_CapturesNativeStderr(t *testing.T) {
	sh := psShell(t)
	res := run(t, sh, `cmd /c "echo OUTLINE & echo BOOM-on-stderr 1>&2 & exit 3"`, 15*time.Second)
	if res.ExitCode != 3 {
		t.Fatalf("native exit code wrong: got %d want 3", res.ExitCode)
	}
	combined := res.Stdout + res.Stderr
	if !strings.Contains(combined, "BOOM-on-stderr") {
		t.Fatalf("native stderr was dropped — the LLM would be blind to the failure reason: stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}
	if !strings.Contains(combined, "OUTLINE") {
		t.Fatalf("native stdout missing: %q", res.Stdout)
	}
}

func TestPowerShell_AmpAmpChaining(t *testing.T) {
	m := testModulePS(t)
	const sess = "amp"
	rr := invoke(t, m, sess, "New-Item -ItemType Directory -Force chained | Out-Null && Set-Location chained && Write-Output DONE")
	if rr.ExitCode != 0 {
		t.Fatalf("&& chain failed: exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !strings.Contains(rr.Stdout, "DONE") {
		t.Fatalf("chained command did not reach the end: %q", rr.Stdout)
	}
}

func TestPowerShell_CoreutilsUnshadowed(t *testing.T) {
	m := testModulePS(t)
	const sess = "coreutils"

	step := func(label, command string, wantOut string) {
		t.Helper()
		rr := invoke(t, m, sess, command)
		if rr.ExitCode != 0 {
			t.Fatalf("%s: exit=%d stdout=%q stderr=%q (bash muscle-memory still broken)", label, rr.ExitCode, rr.Stdout, rr.Stderr)
		}
		if wantOut != "" && !strings.Contains(rr.Stdout+rr.Stderr, wantOut) {
			t.Fatalf("%s: missing %q in output: stdout=%q stderr=%q", label, wantOut, rr.Stdout, rr.Stderr)
		}
	}

	step("setup", `mkdir -p proj && printf 'x' > proj/a.txt`, "")
	step("cp", "cp proj/a.txt proj/b.txt", "")
	step("mv", "mv proj/b.txt proj/c.txt", "")
	step("rm -rf", "rm -rf proj", "")
	if rr := invoke(t, m, sess, "Test-Path proj"); strings.Contains(rr.Stdout, "True") {
		t.Fatalf("rm -rf did not delete the tree: %q", rr.Stdout)
	}
}

func TestPowerShell_TimeoutKillsTree(t *testing.T) {
	sh := psShell(t)
	res, err := sh.run(context.Background(), "Start-Sleep -Seconds 30", 1*time.Second)
	if err != errTimeout || !res.TimedOut {
		t.Fatalf("expected timeout, got err=%v res=%+v", err, res)
	}
	if !sh.isClosed() {
		t.Fatal("shell not closed after timeout")
	}
}
