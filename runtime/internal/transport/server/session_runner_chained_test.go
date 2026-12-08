package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"
)

func TestSessionRunner_ChainedHookPublishesBetweenTurns(t *testing.T) {
	var mu sync.Mutex
	var order []string
	record := func(s string) {
		mu.Lock()
		order = append(order, s)
		mu.Unlock()
	}
	release := make(chan struct{})
	turns := 0
	exec := func(_ context.Context, _ agentrun.TurnInput) error {
		mu.Lock()
		turns++
		n := turns
		mu.Unlock()
		record("turn")
		if n == 1 {
			<-release
		}
		return nil
	}
	r := newSessionRunner(exec, time.Minute, testLogger())
	r.turnChainedHook = func(string, error) { record("chained") }
	ended := make(chan struct{}, 2)
	r.turnEndedHook = func(string, string, string, string, error) {
		record("ended")
		ended <- struct{}{}
	}

	r.WakeSession("app", "sess", "u")
	waitUntil(t, func() bool { mu.Lock(); defer mu.Unlock(); return turns == 1 }, "first turn started")
	r.WakeSession("app", "sess", "u")
	close(release)
	<-ended

	mu.Lock()
	defer mu.Unlock()
	want := []string{"turn", "chained", "turn", "ended"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
}

func TestSessionRunner_SingleTurnSkipsChainedHook(t *testing.T) {
	r := newSessionRunner(func(context.Context, agentrun.TurnInput) error { return nil }, time.Minute, testLogger())
	chained := make(chan struct{}, 1)
	r.turnChainedHook = func(string, error) { chained <- struct{}{} }
	ended := make(chan struct{}, 1)
	r.turnEndedHook = func(string, string, string, string, error) { ended <- struct{}{} }
	r.WakeSession("app", "sess", "u")
	<-ended
	select {
	case <-chained:
		t.Fatal("a lone turn must not fire the chained hook")
	default:
	}
}
