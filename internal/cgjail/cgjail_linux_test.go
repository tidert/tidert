//go:build linux

package cgjail

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func setupOrSkip(t *testing.T) string {
	t.Helper()
	if os.Getenv("CGJAIL_LIVE") != "1" {
		t.Skip("set CGJAIL_LIVE=1 and run inside a delegated cgroup (systemd-run --user -p Delegate=yes)")
	}
	jails, err := Setup(Limits{MemoryBytes: 1 << 30, CPUs: 2, Pids: 400})
	if err != nil {
		t.Skipf("no delegated cgroup here: %v", err)
	}
	return jails
}

func runIn(t *testing.T, jails string, l Limits, script string, timeout time.Duration) (string, *Jail) {
	t.Helper()
	j, err := New(jails, l)
	if err != nil || j == nil {
		t.Fatalf("jail: %v", err)
	}
	cmd := exec.Command("bash", "-c", script)
	j.Attach(cmd)
	done := make(chan []byte, 1)
	go func() { out, _ := cmd.CombinedOutput(); done <- out }()
	select {
	case out := <-done:
		return string(out), j
	case <-time.After(timeout):
		j.Close()
		t.Fatalf("command not contained within %s", timeout)
	}
	return "", j
}

func TestLive_AMemoryHogIsKilledAloneAndTheServerStays(t *testing.T) {
	jails := setupOrSkip(t)
	out, j := runIn(t, jails, Limits{MemoryBytes: 256 << 20, CPUs: 1, Pids: 64}, `x=$(head -c 900M /dev/zero | tr '\0' a); echo survived-${#x}`, 60*time.Second)
	defer j.Close()
	if strings.Contains(out, "survived") {
		t.Fatalf("a command above its memory must be stopped: %q", out)
	}
	if !j.OOMKilled() {
		t.Fatal("the kernel reports the memory kill")
	}
	if err := exec.Command("true").Run(); err != nil {
		t.Fatalf("the rest of the server keeps running: %v", err)
	}
}

func TestLive_AForkBombHitsItsCeiling(t *testing.T) {
	jails := setupOrSkip(t)
	out, j := runIn(t, jails, Limits{MemoryBytes: 256 << 20, CPUs: 1, Pids: 64}, `for i in $(seq 1 500); do sleep 30 & done 2>&1 | tail -1; echo count=$(jobs -p | wc -l)`, 60*time.Second)
	defer j.Close()
	b, _ := os.ReadFile(filepath.Join(j.Dir(), "pids.peak"))
	if peak, _ := strconv.Atoi(strings.TrimSpace(string(b))); peak > 64 {
		t.Fatalf("never more than 64 processes, peak %d", peak)
	}
	if !strings.Contains(out, "Resource temporarily unavailable") && !strings.Contains(out, "retry") && !strings.Contains(out, "Ressource temporairement non disponible") {
		t.Logf("fork output: %q", out)
	}
	j.Close()
	if _, err := os.Stat(j.Dir()); err == nil {
		t.Fatal("closing the jail kills every leftover process and removes it")
	}
}

func TestLive_ASpinningLoopGetsOnlyItsShareOfCPU(t *testing.T) {
	jails := setupOrSkip(t)
	_, j := runIn(t, jails, Limits{MemoryBytes: 256 << 20, CPUs: 0.5, Pids: 64}, `timeout 3 bash -c 'while :; do :; done'; true`, 30*time.Second)
	defer j.Close()
	b, _ := os.ReadFile(filepath.Join(j.Dir(), "cpu.stat"))
	var usage int64
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "usage_usec" {
			usage, _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	if usage == 0 || usage > 2_200_000 {
		t.Fatalf("3 s of spinning at half a CPU uses about 1.5 s of CPU, got %d µs", usage)
	}
	t.Logf("CPU used in 3 s at 0.5 CPU: %.2f s", float64(usage)/1e6)
}

func TestLive_ABackgroundLeftoverDiesWithItsJail(t *testing.T) {
	jails := setupOrSkip(t)
	marker := filepath.Join(t.TempDir(), "still-alive")
	_, j := runIn(t, jails, Limits{MemoryBytes: 256 << 20, CPUs: 1, Pids: 64}, `(sleep 2; touch `+marker+`) >/dev/null 2>&1 & disown; echo started`, 10*time.Second)
	j.Close()
	time.Sleep(3 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a process left in the background is killed with its jail")
	}
}
