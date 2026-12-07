package server

import (
	"context"
	"testing"
	"time"
)

func drainDaemon(t *testing.T) *Daemon {
	old := turnDrainPoll
	turnDrainPoll = 5 * time.Millisecond
	t.Cleanup(func() { turnDrainPoll = old })
	return &Daemon{sessionRunner: newSessionRunner(nil, 0, nil)}
}

func TestDrainTurns_WaitsForARunningTurnToFinish(t *testing.T) {
	d := drainDaemon(t)
	_, cancel := context.WithCancelCause(context.Background())
	d.sessionRunner.registerCancel("s-1", cancel)
	go func() {
		time.Sleep(50 * time.Millisecond)
		d.sessionRunner.clearCancel("s-1")
	}()
	start := time.Now()
	if !d.drainTurns(5 * time.Second) {
		t.Fatal("the turn finished within the window")
	}
	if waited := time.Since(start); waited < 40*time.Millisecond || waited > 2*time.Second {
		t.Fatalf("waited %v, want about the turn's remaining time", waited)
	}
}

func TestDrainTurns_NeverWaitsPastItsWindow(t *testing.T) {
	d := drainDaemon(t)
	_, cancel := context.WithCancelCause(context.Background())
	d.sessionRunner.registerCancel("s-2", cancel)
	start := time.Now()
	if d.drainTurns(60 * time.Millisecond) {
		t.Fatal("a turn still running is reported")
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("waited %v past a 60ms window", waited)
	}
}

func TestDrainTurns_IdleDaemonStopsAtOnce(t *testing.T) {
	d := drainDaemon(t)
	start := time.Now()
	if !d.drainTurns(time.Minute) || time.Since(start) > 50*time.Millisecond {
		t.Fatal("nothing running: no wait")
	}
}
