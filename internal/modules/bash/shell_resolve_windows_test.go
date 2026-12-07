//go:build windows

package bash

import "testing"

func TestWindowsBash_NeverWSLStub(t *testing.T) {
	for _, p := range []string{
		`C:\Windows\System32\bash.exe`,
		`c:\windows\system32\BASH.EXE`,
		`C:\Windows\Sysnative\bash.exe`,
	} {
		if !isWSLBash(p) {
			t.Errorf("isWSLBash(%q) = false, want true (WSL launcher)", p)
		}
	}
	for _, p := range []string{
		`C:\Program Files\Git\usr\bin\bash.exe`,
		`C:\Program Files\Git\bin\bash.exe`,
	} {
		if isWSLBash(p) {
			t.Errorf("isWSLBash(%q) = true, want false (real Git bash)", p)
		}
	}

	if p := lookShell("bash"); p != "" && isWSLBash(p) {
		t.Fatalf("lookShell(\"bash\") returned the WSL stub: %q", p)
	}
	kind, path, err := detectShell("bash")
	if err == nil && kind == "bash" && isWSLBash(path) {
		t.Fatalf("detectShell picked the WSL stub: %q", path)
	}
}
