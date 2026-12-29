package bgtask_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/bgtask"
	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/modules/bash"
	"github.com/tidert/tidert/runtime/pkg/harness"
)

type recordingSink struct {
	mu     sync.Mutex
	events []sessionstore.Event
}

func (s *recordingSink) AppendDurable(_ context.Context, ev sessionstore.Event) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
	return uint64(len(s.events)), nil
}

func (s *recordingSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.events)
}

func newPromotedBashHarness(t *testing.T, workdir string, threshold time.Duration) (*bash.Module, *bgtask.Manager, *bgtask.PromotingDispatcher, *recordingSink) {
	t.Helper()
	m := bash.New()
	if err := m.Init(context.Background(), map[string]any{"workdir": workdir, "shell": "bash"}); err != nil {
		t.Fatalf("bash.Init: %v", err)
	}
	if !m.HasShell() {
		t.Skip("no bash available")
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("bash.Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	disp := bashDispatcher{m: m}
	mgr := bgtask.New()
	mgr.AttachDispatcher(disp)
	sink := &recordingSink{}
	mgr.AttachSink(sink)
	pd := bgtask.NewPromotingDispatcher(disp, mgr, threshold)
	return m, mgr, pd, sink
}

func TestPromotingDispatcher_BashForegroundStdinEOF_StatePersistence_AndCapSafety(t *testing.T) {
	dir := t.TempDir()
	_, mgr, pd, sink := newPromotedBashHarness(t, dir, 2*time.Minute)
	mgr.MaxTasksPerSession = 5

	const sid = "prod_fg"

	// 1. Commands reading stdin until EOF (cat, read -p) must return in <500ms, never deadlock for 2m.
	for _, cmd := range []string{
		`cat`,
		`read -p "Prompt: " ans || true; printf 'ANS=[%s]\n' "$ans"`,
	} {
		start := time.Now()
		out := pd.Dispatch(context.Background(), harness.ToolInvocation{
			Name:      "bash.run",
			SessionID: sid,
			AppID:     "app",
			Args:      map[string]any{"command": cmd},
		})
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("foreground command %q hung for %s waiting on stdin pipe", cmd, elapsed)
		}
		if out.Status != "completed" {
			t.Fatalf("command %q failed: status=%q err=%q", cmd, out.Status, out.Error)
		}
	}

	// 2. Persistent session state (mkdir + cd + export + shell function) survives across foreground calls.
	out1 := pd.Dispatch(context.Background(), harness.ToolInvocation{
		Name:      "bash.run",
		SessionID: sid,
		AppID:     "app",
		Args:      map[string]any{"command": `mkdir -p nested && cd nested && export NZELA_FLAG=persisted_ok && greet_fn() { echo "FN:$NZELA_FLAG"; }`},
	})
	if out1.Status != "completed" {
		t.Fatalf("setup call failed: %q", out1.Error)
	}
	out2 := pd.Dispatch(context.Background(), harness.ToolInvocation{
		Name:      "bash.run",
		SessionID: sid,
		AppID:     "app",
		Args:      map[string]any{"command": `printf 'BASENAME=%s VAL=%s\n' "$(basename "$PWD")" "$(greet_fn)"`},
	})
	if out2.Status != "completed" || !strings.Contains(out2.Parts[0].Text, "BASENAME=nested VAL=FN:persisted_ok") {
		t.Fatalf("persistent shell state lost through PromotingDispatcher: status=%q parts=%+v", out2.Status, out2.Parts)
	}

	// 3. Foreground dev server hint still triggers immediately (<500ms).
	start := time.Now()
	srvOut := pd.Dispatch(context.Background(), harness.ToolInvocation{
		Name:      "bash.run",
		SessionID: sid,
		AppID:     "app",
		Args:      map[string]any{"command": "npm run dev"},
	})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("foreground dev server hint took %s", elapsed)
	}
	if srvOut.Status != "errored" || !strings.Contains(srvOut.Error, "background_run") {
		t.Fatalf("expected fast background_run guidance, got status=%q err=%q", srvOut.Status, srvOut.Error)
	}

	// 4. Running 25 foreground commands with MaxTasksPerSession=5 must NEVER hit cap or leak background events/tasks.
	for i := 0; i < 25; i++ {
		o := pd.Dispatch(context.Background(), harness.ToolInvocation{
			Name:      "bash.run",
			SessionID: sid,
			AppID:     "app",
			Args:      map[string]any{"command": "echo ok"},
		})
		if o.Status != "completed" {
			t.Fatalf("call %d failed: %q", i, o.Error)
		}
	}
	tasks, err := mgr.List(context.Background(), sid)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("unpromoted foreground calls leaked into background List: len=%d err=%v", len(tasks), err)
	}
	if got := sink.count(); got != 0 {
		t.Fatalf("unpromoted foreground calls emitted %d EventBackgroundTask events, want 0", got)
	}
}

func TestPromotingDispatcher_PromotedShellDoesNotBlockSubsequentForegroundCalls(t *testing.T) {
	dir := t.TempDir()
	_, mgr, pd, sink := newPromotedBashHarness(t, dir, 2*time.Minute)
	const sid = "prod_promote"

	// Custom dev server not caught by static hint: prints localhost URL and stays alive.
	start := time.Now()
	promOut := pd.Dispatch(context.Background(), harness.ToolInvocation{
		Name:      "bash.run",
		SessionID: sid,
		AppID:     "app",
		Args:      map[string]any{"command": `mkdir -p srv && cd srv && printf 'Custom server ready at http://localhost:19876/\n' && sleep 30`},
	})
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("custom dev server took %s to auto-promote", elapsed)
	}
	if promOut.Metadata["promoted"] != true {
		t.Fatalf("expected promoted=true, got %+v", promOut.Metadata)
	}
	taskID, _ := promOut.Metadata["promoted_task_id"].(string)
	if taskID == "" {
		t.Fatalf("missing promoted_task_id: %+v", promOut.Metadata)
	}
	defer func() { _ = mgr.Cancel(context.Background(), sid, taskID) }()

	if sink.count() != 1 {
		t.Fatalf("expected 1 running EventBackgroundTask after promotion, got %d", sink.count())
	}

	// Immediately run a foreground bash.run in the SAME session while the promoted shell is sleeping!
	fgStart := time.Now()
	fgOut := pd.Dispatch(context.Background(), harness.ToolInvocation{
		Name:      "bash.run",
		SessionID: sid,
		AppID:     "app",
		Args:      map[string]any{"command": `echo "FG_UNBLOCKED"`},
	})
	if fgElapsed := time.Since(fgStart); fgElapsed > 2*time.Second {
		t.Fatalf("subsequent foreground bash.run blocked behind promoted shell for %s", fgElapsed)
	}
	if fgOut.Status != "completed" || !strings.Contains(fgOut.Parts[0].Text, "FG_UNBLOCKED") {
		t.Fatalf("subsequent foreground call failed: status=%q parts=%+v", fgOut.Status, fgOut.Parts)
	}
}
