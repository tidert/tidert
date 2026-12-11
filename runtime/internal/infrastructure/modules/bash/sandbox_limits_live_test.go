//go:build linux

package bash

import (
	"os"
	"strings"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/cgjail"
)

func limitedSandboxModule(t *testing.T) *Module {
	t.Helper()
	if os.Getenv("CGJAIL_LIVE") != "1" {
		t.Skip("set CGJAIL_LIVE=1 and run inside a delegated cgroup")
	}
	jails, err := cgjail.Setup(cgjail.Limits{MemoryBytes: 1 << 30, CPUs: 2, Pids: 400})
	if err != nil {
		t.Skipf("no delegated cgroup: %v", err)
	}
	t.Setenv(cgjail.JailsEnv, jails)
	t.Setenv(cgjail.LimitsEnv, "memory=256M cpus=1 pids=64")
	m, _ := sandboxedModule(t)
	return m
}

func TestLiveLimits_AnAgentCommandCannotEatTheServer(t *testing.T) {
	m := limitedSandboxModule(t)
	out := invoke(t, m, "L1", `x=$(head -c 900M /dev/zero | tr '\0' a); echo survived-${#x}`)
	if strings.Contains(out.Stdout, "survived") {
		t.Fatalf("an agent command above its memory is stopped: %+v", out)
	}
	t.Logf("memory hog: exit=%d stderr=%q", out.ExitCode, out.Stderr)
	out = invoke(t, m, "L2", `for i in $(seq 1 300); do sleep 5 & done 2>&1 | tail -1; echo alive=$(ls /proc | grep -c '^[0-9]')`)
	t.Logf("fork flood: %q", out.Stdout)
	if n := strings.TrimSpace(out.Stdout[strings.LastIndex(out.Stdout, "alive=")+6:]); n != "" {
		var alive int
		for _, c := range n {
			if c >= '0' && c <= '9' {
				alive = alive*10 + int(c-'0')
			} else {
				break
			}
		}
		if alive > 70 {
			t.Fatalf("an agent command never runs more than its 64 processes: %d", alive)
		}
	}
	out = invoke(t, m, "L3", "echo still-working")
	if !strings.Contains(out.Stdout, "still-working") {
		t.Fatalf("the next command of the agent works normally: %+v", out)
	}
}
