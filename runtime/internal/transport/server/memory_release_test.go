package server

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestReleaseWhenQuiet_OnceAfterActivityStops(t *testing.T) {
	var turns, releases atomic.Uint64
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go releaseWhenQuiet(ctx, 10*time.Millisecond, turns.Load, func() { releases.Add(1) })

	time.Sleep(60 * time.Millisecond)
	if releases.Load() != 0 {
		t.Fatal("released with no activity at all")
	}
	for range 8 {
		turns.Add(1)
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(80 * time.Millisecond)
	if releases.Load() != 1 {
		t.Fatalf("one release once activity stops, got %d", releases.Load())
	}
}
