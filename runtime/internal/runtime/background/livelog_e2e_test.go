package background_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/background"
)

type streamingDispatcher struct {
	lines    []string
	cadence  time.Duration
	released atomic.Bool
}

func (s *streamingDispatcher) Dispatch(ctx context.Context, _ agentrun.ToolInvocation) agentrun.ToolOutcome {
	sink := tool.LiveSinkFromContext(ctx)
	for i, line := range s.lines {
		select {
		case <-ctx.Done():
			return agentrun.ToolOutcome{Status: "cancelled", Error: ctx.Err().Error()}
		default:
		}
		if sink != nil {
			_, _ = sink.Write([]byte(line + "\n"))
		}
		if i < len(s.lines)-1 && s.cadence > 0 {
			time.Sleep(s.cadence)
		}
	}
	s.released.Store(true)
	return agentrun.ToolOutcome{
		Status: "completed",
		Parts: []sessionstore.MessagePart{
			{Type: sessionstore.PartTypeText, Text: "done"},
		},
	}
}

func TestLiveLog_E2E_StatusReturnsLiveOutputWhileRunning(t *testing.T) {
	disp := &streamingDispatcher{
		lines: []string{
			"npm install: resolving dependencies...",
			"npm install: 100 packages added",
			"npm install: build complete",
			"npm install: starting tests",
			"npm install: 12 / 50 tests passed",
		},
		cadence: 80 * time.Millisecond,
	}

	mgr := background.New()
	mgr.AttachDispatcher(disp)

	taskID, err := mgr.Launch(context.Background(), agentrun.LaunchRequest{
		SessionID: "s1",
		Tool:      "bash.run",
		Args:      map[string]any{"command": "fake"},
	})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}

	var st agentrun.BackgroundStatus
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st, err = mgr.Status(context.Background(), "s1", taskID)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.Log != "" && strings.Count(st.Log, "npm install:") >= 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(st.Log, "npm install: 100 packages added") {
		t.Fatalf("live log did not surface the 2nd streamed line.\nstate=%q log=%q", st.State, st.Log)
	}
	t.Logf("OK — mid-run Status carried %d live lines:\n%s",
		strings.Count(st.Log, "\n"), st.Log)

	final, err := mgr.Wait(context.Background(), "s1", taskID, 5)
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if final.State != "completed" {
		t.Errorf("final state=%q want completed", final.State)
	}
	if !strings.Contains(final.Log, "npm install: 12 / 50 tests passed") {
		t.Errorf("post-completion log lost the last streamed line: %q", final.Log)
	}
}
