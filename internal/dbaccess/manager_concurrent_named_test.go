package dbaccess

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type concurrentNamedDB struct {
	id     int64
	closed atomic.Bool
}

func (d *concurrentNamedDB) Kind() string { return "concurrentnamed" }
func (d *concurrentNamedDB) Query(ctx context.Context, q string, a ...any) (*Result, error) {
	if d.closed.Load() {
		return nil, concurrentNamedErr("concurrentnamed: database is closed")
	}
	return &Result{Rows: []Row{{"ok": 1}}, RowCount: 1}, nil
}
func (d *concurrentNamedDB) Schema(ctx context.Context) (*Catalog, error) { return &Catalog{}, nil }
func (d *concurrentNamedDB) Close() error                                 { d.closed.Store(true); return nil }

type concurrentNamedErr string

func (e concurrentNamedErr) Error() string { return string(e) }

var concurrentNamedOpens atomic.Int64

// TestManager_Named_ConcurrentFirstAccessSingleFlights guards against a real
// bug: N goroutines racing Named() on the same not-yet-cached key used to
// each open their own physical connection, and every earlier winner's handle
// got closed out from under it as later winners overwrote the cache entry -
// only the last opener's handle stayed usable. Fixed by coalescing concurrent
// first-access callers into one physical Open() via Manager.inflight.
func TestManager_Named_ConcurrentFirstAccessSingleFlights(t *testing.T) {
	concurrentNamedOpens.Store(0)
	Register("concurrentnamed", func(ctx context.Context, cfg ConnConfig) (DB, error) {
		n := concurrentNamedOpens.Add(1)
		time.Sleep(20 * time.Millisecond)
		return &concurrentNamedDB{id: n}, nil
	})

	mgr := NewManager(256, 30*time.Minute)
	defer mgr.Shutdown()
	cfg := ConnConfig{Name: "shared", Kind: "concurrentnamed"}

	const n = 30
	var wg sync.WaitGroup
	start := make(chan struct{})
	handles := make([]DB, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			handles[i], errs[i] = mgr.Named(context.Background(), "app", cfg)
		}(i)
	}
	close(start)
	wg.Wait()

	if opens := concurrentNamedOpens.Load(); opens != 1 {
		t.Fatalf("expected exactly 1 physical open across %d concurrent first-access callers, got %d", n, opens)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("handle %d: unexpected error: %v", i, err)
		}
		if _, qerr := handles[i].Query(context.Background(), "SELECT 1"); qerr != nil {
			t.Fatalf("handle %d was closed out from under its caller: %v", i, qerr)
		}
	}

	pooled, err := mgr.Named(context.Background(), "app", cfg)
	if err != nil {
		t.Fatalf("post-race lookup: %v", err)
	}
	if _, qerr := pooled.Query(context.Background(), "SELECT 1"); qerr != nil {
		t.Fatalf("pooled entry was closed after the race: %v", qerr)
	}
	if concurrentNamedOpens.Load() != 1 {
		t.Fatalf("post-race lookup triggered a second physical open: %d", concurrentNamedOpens.Load())
	}
}
