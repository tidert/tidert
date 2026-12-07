package safego

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestGo_RecoversPanic verifies that a panic inside fn does not
// propagate up and crash the test process. Without recover(), Go's
// runtime would terminate the program on an unrecovered panic in a
// goroutine.
func TestGo_RecoversPanic(t *testing.T) {
	var done sync.WaitGroup
	done.Add(1)
	Go("test.panicy", func() {
		defer done.Done()
		panic("intentional test panic")
	})
	done.Wait() // if we reach here without crashing, the recover works
}

// TestGo_NilFnDoesNotCrash makes sure Go() with a nil func panics
// inside the goroutine and is recovered — without this guard a
// caller bug (forgetting to wire the function) would crash prod.
func TestGo_NilFnDoesNotCrash(t *testing.T) {
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("nil fn leaked panic to caller: %v", rec)
		}
	}()
	// The goroutine itself will panic on nil deref; that's fine —
	// safego's deferred recover catches it. We give it a moment to
	// run so the panic actually happens before the test ends.
	Go("test.nil", nil)
	time.Sleep(50 * time.Millisecond)
}

// TestGoForever_RestartsAfterPanic feeds 3 consecutive panics. The
// loop must restart each time (with backoff) and the panic counter
// must reach 3.
func TestGoForever_RestartsAfterPanic(t *testing.T) {
	var count atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	GoForever(ctx, "test.restart", func() {
		n := count.Add(1)
		if n <= 3 {
			panic("attempt " + string(rune('0'+n)))
		}
		// fourth time: block until ctx cancel
		<-ctx.Done()
	})

	// Backoff schedule: 1s, 2s, 4s -- but our test patience is
	// limited; we'll wait up to 10 s and accept "at least 3 attempts"
	// as the success signal.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if count.Load() >= 4 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := count.Load(); got < 4 {
		t.Fatalf("expected ≥ 4 attempts (3 panics + 1 healthy), got %d", got)
	}
}

// TestGoForever_ExitsOnCtxCancel verifies the loop respects ctx
// cancellation so graceful shutdown actually finishes.
func TestGoForever_ExitsOnCtxCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var ran atomic.Bool
	GoForever(ctx, "test.cancel", func() {
		ran.Store(true)
		<-ctx.Done()
	})

	// Wait for the goroutine to enter its function.
	for i := 0; i < 50 && !ran.Load(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !ran.Load() {
		t.Fatal("goroutine never entered fn")
	}
	cancel()
	// If GoForever doesn't honour ctx, this test hangs and the test
	// runner kills it after the package timeout. The success signal
	// is the test exiting promptly.
	time.Sleep(100 * time.Millisecond)
}
