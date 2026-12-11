package subagent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tidert/tidert/runtime/pkg/harness"
)

type reaperRunner struct {
	block <-chan struct{}
}

func (r reaperRunner) RunSubAgent(ctx context.Context, _ harness.SubAgentSpec) (harness.AgentResult, error) {
	if r.block != nil {
		select {
		case <-r.block:
		case <-ctx.Done():
		}
	}
	return harness.AgentResult{Content: "ok"}, nil
}

func rootCount(m *Manager) int {
	n := 0
	m.roots.Range(func(_, _ any) bool { n++; return true })
	return n
}

func TestManager_ReapsTerminalAgentsAndEmptyRoots(t *testing.T) {
	var nowNano atomic.Int64
	base := time.Unix(1_700_000_000, 0)
	nowNano.Store(base.UnixNano())

	m := New(nil)
	m.now = func() time.Time { return time.Unix(0, nowNano.Load()) }
	m.RetainCompleted = time.Minute
	m.AttachRunner(reaperRunner{})

	id, err := m.Spawn(context.Background(), SpawnRequest{RootSession: "root", AgentID: "a"})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := m.Wait(context.Background(), "root", id, 2*time.Second); err != nil {
		t.Fatalf("wait: %v", err)
	}

	m.reapAll()
	if got := len(m.List("root")); got != 1 {
		t.Fatalf("inside retention: List=%d, want 1 (reaped too early)", got)
	}

	nowNano.Store(base.Add(2 * time.Minute).UnixNano())
	m.reapAll()
	if got := len(m.List("root")); got != 0 {
		t.Fatalf("past retention: List=%d, want 0 (agent not reaped)", got)
	}
	if got := rootCount(m); got != 0 {
		t.Fatalf("past retention: roots=%d, want 0 (empty root not removed)", got)
	}
}

func TestManager_ReaperKeepsRunningAgents(t *testing.T) {
	var nowNano atomic.Int64
	base := time.Unix(1_700_000_000, 0)
	nowNano.Store(base.UnixNano())

	m := New(nil)
	m.now = func() time.Time { return time.Unix(0, nowNano.Load()) }
	m.RetainCompleted = time.Minute

	release := make(chan struct{})
	m.AttachRunner(reaperRunner{block: release})

	id, err := m.Spawn(context.Background(), SpawnRequest{RootSession: "root", AgentID: "a"})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}

	nowNano.Store(base.Add(time.Hour).UnixNano())
	m.reapAll()
	if got := len(m.List("root")); got != 1 {
		t.Fatalf("running agent reaped: List=%d, want 1", got)
	}

	close(release)
	if _, err := m.Wait(context.Background(), "root", id, 2*time.Second); err != nil {
		t.Fatalf("wait: %v", err)
	}
	nowNano.Store(base.Add(2 * time.Hour).UnixNano())
	m.reapAll()
	if got := rootCount(m); got != 0 {
		t.Fatalf("after completion: roots=%d, want 0", got)
	}
}

func TestTruncateRunesNeverSplitsACharacter(t *testing.T) {
	got := truncateRunes(strings.Repeat("é", 600), 500)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 500 {
		t.Fatalf("got %d runes, valid=%v", utf8.RuneCountInString(got), utf8.ValidString(got))
	}
}
