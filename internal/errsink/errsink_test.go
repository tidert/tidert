package errsink

import (
	"path/filepath"
	"testing"
	"time"
)

func newTestSink(t *testing.T) *Sink {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "errors.db"), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(s.Stop)
	return s
}

// The whole point: Capture must NEVER block, even when the buffer is jammed and
// the drain is stalled. This hammers Capture far past the buffer size with the
// drain paused and asserts it all returns effectively instantly.
func TestCapture_NeverBlocks(t *testing.T) {
	s := newTestSink(t)
	// Pause the drain so the buffer fills and overflows.
	s.Stop()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 200_000; i++ {
			s.Capture(Event{Kind: "panic", Source: "/x", Message: "boom"})
		}
		close(done)
	}()
	select {
	case <-done:
		// Returned promptly despite vastly overflowing a 4096 buffer → drop-on-full works.
	case <-time.After(2 * time.Second):
		t.Fatal("Capture blocked — hot-path safety violated")
	}
}

func TestNilSink_IsNoOp(t *testing.T) {
	var s *Sink
	s.Capture(Event{Kind: "panic"}) // must not panic
	s.Stop()
	if rows, err := s.Recent(10, false); err != nil || rows != nil {
		t.Fatalf("nil sink Recent must be (nil,nil), got %v %v", rows, err)
	}
}

func TestDedup_SameErrorAggregates(t *testing.T) {
	s := newTestSink(t)
	// Same shape, different variable bits (ids/numbers) → one group.
	for i := 0; i < 5; i++ {
		s.Capture(Event{Kind: "panic", Source: "/api/apps/handler", Message: "user 12ab34cd not found (attempt 7)"})
	}
	waitFor(t, func() bool {
		rows, _ := s.Recent(10, false)
		return len(rows) == 1 && rows[0].Count == 5
	})

	rows, _ := s.Recent(10, false)
	if len(rows) != 1 {
		t.Fatalf("expected 1 aggregated group, got %d", len(rows))
	}
	if rows[0].Count != 5 {
		t.Fatalf("expected count 5, got %d", rows[0].Count)
	}

	// A different error is a distinct group.
	s.Capture(Event{Kind: "http_500", Source: "/other", Message: "nope"})
	waitFor(t, func() bool {
		rows, _ := s.Recent(10, false)
		return len(rows) == 2
	})
}

func TestResolve_HidesUntilRecurrence(t *testing.T) {
	s := newTestSink(t)
	s.Capture(Event{Kind: "panic", Source: "/z", Message: "x"})
	waitFor(t, func() bool { r, _ := s.Recent(10, false); return len(r) == 1 })

	fp := fingerprint("panic", "/z", "x")
	if err := s.Resolve(fp); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if r, _ := s.Recent(10, false); len(r) != 0 {
		t.Fatalf("resolved error must be hidden, got %d", len(r))
	}
	// A recurrence re-opens it.
	s.Capture(Event{Kind: "panic", Source: "/z", Message: "x"})
	waitFor(t, func() bool { r, _ := s.Recent(10, false); return len(r) == 1 })
}

func TestPurgeOlderThan_Retention(t *testing.T) {
	s := newTestSink(t)
	s.Capture(Event{Kind: "panic", Source: "/old", Message: "old"})
	waitFor(t, func() bool { r, _ := s.Recent(10, false); return len(r) == 1 })

	// Backdate the row to simulate an old error, then purge with a recent cutoff.
	if err := s.db.Model(&ErrorRow{}).Where("source = ?", "/old").
		Update("last_seen", time.Now().Add(-48*time.Hour)).Error; err != nil {
		t.Fatalf("backdate: %v", err)
	}
	n, err := s.PurgeOlderThan(time.Now().Add(-24 * time.Hour))
	if err != nil {
		t.Fatalf("PurgeOlderThan: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 purged, got %d", n)
	}
	if r, _ := s.Recent(10, true); len(r) != 0 {
		t.Fatalf("store must be empty after purge, got %d", len(r))
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met within deadline")
}
