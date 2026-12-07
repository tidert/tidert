//go:build windows

package bash

import (
	"context"
	"os/exec"
	"testing"
)

func TestWindows_DefaultsToPowerShell(t *testing.T) {
	m := New()
	m.cfg.Workdir = t.TempDir()
	if err := m.Init(context.Background(), nil); err != nil {
		t.Fatalf("init: %v", err)
	}
	if m.useGoShell {
		t.Fatalf("Windows default must NOT be goshell — that path is opt-in only")
	}
	if m.kind != "powershell" && m.kind != "pwsh" {
		t.Fatalf("Windows default must be powershell/pwsh, got kind=%q useMvdan=%v", m.kind, m.useMvdanSh)
	}
	if m.path == "" {
		t.Fatalf("Windows powershell default must bind a host shell path, got empty")
	}
}

func TestWindows_ExplicitOverrideHonored(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH to exercise the override")
	}
	m := New()
	m.cfg.Workdir = t.TempDir()
	m.cfg.Shell = bash
	if err := m.Init(context.Background(), nil); err != nil {
		t.Fatalf("init: %v", err)
	}
	if m.useGoShell {
		t.Fatalf("explicit shell override should bypass goshell (got goshell)")
	}
}
