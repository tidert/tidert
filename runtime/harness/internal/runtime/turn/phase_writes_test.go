package turn_test

import (
	"context"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/turn"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

type splitSink struct {
	mu      sync.Mutex
	durable []string
	lazy    []string
}

func (s *splitSink) AppendDurable(_ context.Context, ev sessionstore.Event) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.durable = append(s.durable, label(ev))
	return uint64(len(s.durable) + len(s.lazy)), nil
}

func (s *splitSink) Append(_ context.Context, ev sessionstore.Event) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lazy = append(s.lazy, label(ev))
	return uint64(len(s.durable) + len(s.lazy)), nil
}

func label(ev sessionstore.Event) string {
	if ev.Turn != nil && ev.Turn.Phase != "" {
		return ev.Turn.Phase
	}
	return string(ev.Type)
}

func TestTransitionTo_TheStepsBeforeTheModelCallDoNotWaitForTheDisk(t *testing.T) {
	sink := &splitSink{}
	tr, err := turn.New(turn.Options{SessionID: "s", AppID: "a", AgentID: "main", UserID: "u", Pool: turn.NewPool(turn.PoolConfig{GlobalCap: 4, PerAppCap: 4, PerUserCap: 4}), Sink: sink, IDGen: newID()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := tr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range []turn.Phase{turn.PhaseLoading, turn.PhaseRunning, turn.PhasePersisting, turn.PhaseDone} {
		if err := tr.TransitionTo(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if got := sink.lazy; len(got) != 2 || got[0] != "loading" || got[1] != "running" {
		t.Fatalf("written without waiting: %v, want loading and running", got)
	}
	for _, p := range sink.durable {
		if p == "loading" || p == "running" {
			t.Fatalf("%s waited for the disk", p)
		}
	}
}

func TestRecoverInFlight_ATurnLeftPendingIsClosed(t *testing.T) {
	sink := &fakeSink{}
	snap := sessionstore.SessionSnapshot{SessionID: "s1", AppID: "a", UserID: "u", CurrentTurnID: "stale", CurrentTurnPhase: string(turn.PhasePending)}
	n, err := turn.RecoverInFlight(context.Background(), snap, sink)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("a turn that started and never ended stays open after a restart: n=%d", n)
	}
}
