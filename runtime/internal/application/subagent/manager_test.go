package subagent_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"

	"github.com/fluxrt/fluxrt/runtime/internal/application/subagent"
)

type fakeRunner struct {
	fn func(ctx context.Context, spec agentrun.SubAgentSpec) (agentrun.AgentResult, error)
}

func (f fakeRunner) RunSubAgent(ctx context.Context, spec agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
	return f.fn(ctx, spec)
}

func newMgr(fn func(ctx context.Context, spec agentrun.SubAgentSpec) (agentrun.AgentResult, error)) *subagent.Manager {
	m := subagent.New(nil)
	m.AttachRunner(fakeRunner{fn: fn})
	return m
}

func TestSpawnWaitAndTelemetry(t *testing.T) {
	m := newMgr(func(ctx context.Context, spec agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		if r := agentrun.RecorderFromContext(ctx); r != nil {
			r.AddLLMCall(10, 5)
			r.AddToolCall("")
			r.AddToolCall("")
		}
		return agentrun.AgentResult{RunID: spec.RunID, AgentID: spec.AgentID, Content: "answer:" + spec.Task, Status: "completed"}, nil
	})

	id, err := m.Spawn(context.Background(), subagent.SpawnRequest{AppID: "a", RootSession: "root", AgentID: "coding", Task: "build it"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if !strings.HasPrefix(id, "coding#") {
		t.Errorf("run id = %q, want coding#... prefix", id)
	}

	snap, err := m.Wait(context.Background(), "root", id, 2*time.Second)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if snap.Status != "completed" || snap.Content != "answer:build it" {
		t.Errorf("result = %+v", snap)
	}
	if snap.LLMCalls != 1 || snap.TokensIn != 10 || snap.TokensOut != 5 {
		t.Errorf("token telemetry wrong: %+v", snap)
	}
	if snap.ToolCalls != 2 {
		t.Errorf("tool_calls = %d, want 2", snap.ToolCalls)
	}
}

func TestSpawnThreadsInheritContext(t *testing.T) {
	for _, tc := range []struct {
		name    string
		inherit bool
	}{{"fork", true}, {"isolated", false}} {
		t.Run(tc.name, func(t *testing.T) {
			var got agentrun.SubAgentSpec
			done := make(chan struct{})
			m := newMgr(func(ctx context.Context, spec agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
				got = spec
				close(done)
				return agentrun.AgentResult{RunID: spec.RunID, AgentID: spec.AgentID, Status: "completed"}, nil
			})
			if _, err := m.Spawn(context.Background(), subagent.SpawnRequest{
				AppID: "a", RootSession: "root", AgentID: "coding", Task: "t", InheritContext: tc.inherit,
			}); err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("runner never invoked")
			}
			if got.InheritContext != tc.inherit {
				t.Errorf("spec.InheritContext = %v, want %v", got.InheritContext, tc.inherit)
			}
		})
	}
}

func TestSpawnIsNonBlocking(t *testing.T) {
	release := make(chan struct{})
	m := newMgr(func(ctx context.Context, _ agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		<-release
		return agentrun.AgentResult{Status: "completed"}, nil
	})
	start := time.Now()
	if _, err := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "x"}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("Spawn blocked for %s — must return immediately", d)
	}
	close(release)
}

func TestPanicIsIsolated(t *testing.T) {
	m := newMgr(func(_ context.Context, spec agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		if spec.AgentID == "boom" {
			panic("kaboom")
		}
		return agentrun.AgentResult{Content: "fine", Status: "completed"}, nil
	})
	bad, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "boom"})
	good, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "ok"})

	bs, _ := m.Wait(context.Background(), "r", bad, time.Second)
	if bs.Status != "errored" || !strings.Contains(bs.Error, "panic") {
		t.Errorf("panicking agent must be errored, got %+v", bs)
	}
	gs, _ := m.Wait(context.Background(), "r", good, time.Second)
	if gs.Status != "completed" || gs.Content != "fine" {
		t.Errorf("sibling must be unaffected by the panic, got %+v", gs)
	}
}

func TestNestedSpawnIsRefused(t *testing.T) {
	m := newMgr(func(_ context.Context, _ agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		return agentrun.AgentResult{Status: "completed"}, nil
	})
	a, err := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "b", ParentRunID: a}); !errors.Is(err, subagent.ErrNoNestedSpawn) {
		t.Errorf("a sub-agent spawning another must be refused with ErrNoNestedSpawn, got %v", err)
	}
}

func TestBudgetGuard(t *testing.T) {
	m := newMgr(func(_ context.Context, _ agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		return agentrun.AgentResult{Status: "completed"}, nil
	})
	m.MaxAgentsPerRoot = 2
	if _, err := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "b"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "c"}); !errors.Is(err, subagent.ErrBudget) {
		t.Errorf("spawn beyond budget must fail with ErrBudget, got %v", err)
	}
}

func TestCancelStopsOnlyThatAgent(t *testing.T) {
	m := newMgr(func(ctx context.Context, _ agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		<-ctx.Done()
		return agentrun.AgentResult{Status: "cancelled"}, ctx.Err()
	})
	target, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "target"})
	sibling, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "sibling"})

	if err := m.Cancel("r", target); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	cs, _ := m.Wait(context.Background(), "r", target, time.Second)
	if cs.Status != "cancelled" {
		t.Errorf("the cancelled agent must stop, got %q", cs.Status)
	}
	if s, _ := m.Status("r", sibling); s.Status != "running" {
		t.Errorf("its sibling keeps running, got %q", s.Status)
	}
	m.CancelAll("r")
}

func TestCancelAll(t *testing.T) {
	m := newMgr(func(ctx context.Context, _ agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		<-ctx.Done()
		return agentrun.AgentResult{Status: "cancelled"}, ctx.Err()
	})
	a, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "a"})
	b, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "b"})
	keep, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "other", AgentID: "keep"})

	if n := m.CancelAll("r"); n != 2 {
		t.Fatalf("CancelAll signalled %d agents, want 2", n)
	}
	for _, id := range []string{a, b} {
		s, _ := m.Wait(context.Background(), "r", id, time.Second)
		if s.Status != "cancelled" {
			t.Errorf("agent %s status = %q, want cancelled", id, s.Status)
		}
	}

	if s, _ := m.Status("other", keep); s.Status != "running" {
		t.Errorf("agent in another session must survive, got %q", s.Status)
	}

	if n := m.CancelAll("does-not-exist"); n != 0 {
		t.Errorf("CancelAll on unknown root = %d, want 0", n)
	}
	m.CancelAll("other")
}

func TestNoAgentBlocksAnother(t *testing.T) {
	m := newMgr(func(ctx context.Context, spec agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		if spec.AgentID == "slow" {
			time.Sleep(500 * time.Millisecond)
		}
		return agentrun.AgentResult{Content: spec.AgentID, Status: "completed"}, nil
	})
	_, _ = m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "slow"})
	fast, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "r", AgentID: "fast"})

	start := time.Now()
	fs, err := m.Wait(context.Background(), "r", fast, time.Second)
	if err != nil || fs.Status != "completed" {
		t.Fatalf("fast agent failed: %+v %v", fs, err)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("fast agent was blocked by the slow one (%s) — independence broken", d)
	}
}

func TestNestedSpawnAttemptNeverDeadlocks(t *testing.T) {
	m := subagent.New(nil)
	m.AttachRunner(fakeRunner{fn: func(ctx context.Context, spec agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		if _, err := m.Spawn(ctx, subagent.SpawnRequest{RootSession: "root", AgentID: "c", ParentRunID: spec.RunID}); !errors.Is(err, subagent.ErrNoNestedSpawn) {
			return agentrun.AgentResult{}, err
		}
		return agentrun.AgentResult{Content: "done alone", Status: "completed"}, nil
	}})

	id, _ := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "root", AgentID: "root"})
	s, err := m.Wait(context.Background(), "root", id, 5*time.Second)
	if err != nil || s.Status != "completed" || s.Content != "done alone" {
		t.Fatalf("a refused nested spawn returns to the agent, which finishes on its own: %+v %v", s, err)
	}
}

func TestStress_ThousandsOfConcurrentAgents(t *testing.T) {
	m := newMgr(func(ctx context.Context, _ agentrun.SubAgentSpec) (agentrun.AgentResult, error) {
		if r := agentrun.RecorderFromContext(ctx); r != nil {
			r.AddLLMCall(1, 1)
		}
		return agentrun.AgentResult{Status: "completed"}, nil
	})
	const n = 3000
	ids := make([]string, n)
	for i := 0; i < n; i++ {
		id, err := m.Spawn(context.Background(), subagent.SpawnRequest{RootSession: "root", AgentID: "w"})
		if err != nil {
			t.Fatalf("spawn %d: %v", i, err)
		}
		ids[i] = id
	}
	snaps, err := m.WaitAll(context.Background(), "root", ids, 30*time.Second)
	if err != nil {
		t.Fatalf("WaitAll: %v", err)
	}
	for i, s := range snaps {
		if s.Status != "completed" {
			t.Fatalf("agent %d not completed: %+v", i, s)
		}
	}
	if got := len(m.List("root")); got != n {
		t.Errorf("list = %d, want %d", got, n)
	}
}
