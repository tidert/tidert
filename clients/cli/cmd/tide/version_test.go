package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionFlag_SaysTheVersionTheReleaseStamped(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tide")
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.version=v9.8.7", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, flag := range []string{"--version", "-v"} {
		out, err := exec.Command(bin, flag).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", flag, err, out)
		}
		if !strings.Contains(string(out), "v9.8.7") {
			t.Errorf("tide %s says %q, want the stamped version v9.8.7", flag, strings.TrimSpace(string(out)))
		}
	}
}
