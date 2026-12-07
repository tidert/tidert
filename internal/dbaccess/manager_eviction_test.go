package dbaccess

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

type slowEvictFakeDB struct {
	closed atomic.Bool
}

func (d *slowEvictFakeDB) Kind() string { return "sloweviction" }
func (d *slowEvictFakeDB) Query(ctx context.Context, q string, args ...any) (*Result, error) {
	time.Sleep(150 * time.Millisecond)
	if d.closed.Load() {
		return nil, fmt.Errorf("sloweviction: closed mid-query")
	}
	return &Result{Rows: []Row{{"ok": 1}}, RowCount: 1}, nil
}
func (d *slowEvictFakeDB) Schema(ctx context.Context) (*Catalog, error) { return &Catalog{}, nil }
func (d *slowEvictFakeDB) Close() error                                 { d.closed.Store(true); return nil }

func init() {
	Register("sloweviction", func(ctx context.Context, cfg ConnConfig) (DB, error) {
		return &slowEvictFakeDB{}, nil
	})
}

// TestManager_InFlightQuery_SurvivesEvictionPressureFromOtherApps guards a
// real cross-app hazard: the Manager is shared by every app in the daemon,
// and a small pool (or just enough distinct connections across busy apps)
// used to let an unrelated app's brand-new Named() call evict and close a
// connection another app was actively mid-query on - silently breaking a
// live, in-flight query it never touched, since evictLocked picked purely by
// least-recently-touched with no notion of "currently in use". Fixed by
// refDB/mentry.inUse: evictLocked now skips any entry with a call in flight.
func TestManager_InFlightQuery_SurvivesEvictionPressureFromOtherApps(t *testing.T) {
	mgr := NewManager(1, 30*time.Minute)
	defer mgr.Shutdown()

	cfgA := ConnConfig{Name: "slow", Kind: "sloweviction"}
	dbA, err := mgr.Named(context.Background(), "appA", cfgA)
	if err != nil {
		t.Fatalf("appA open: %v", err)
	}

	resCh := make(chan error, 1)
	go func() {
		_, qerr := dbA.Query(context.Background(), "SELECT 1")
		resCh <- qerr
	}()
	time.Sleep(30 * time.Millisecond) // let appA's Query() start and be mid-flight

	for i := 0; i < 5; i++ {
		cfg := ConnConfig{Name: fmt.Sprintf("other-%d", i), Kind: "sloweviction"}
		if _, err := mgr.Named(context.Background(), "otherApp", cfg); err != nil {
			t.Fatalf("other app open %d: %v", i, err)
		}
	}

	select {
	case qerr := <-resCh:
		if qerr != nil {
			t.Fatalf("appA's in-flight query was killed by unrelated apps' eviction pressure: %v", qerr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("appA's in-flight query never returned")
	}
}

func TestManager_Close_WaitsForInFlightQueryBeforeClosing(t *testing.T) {
	mgr := NewManager(4, 30*time.Minute)
	defer mgr.Shutdown()

	cfg := ConnConfig{Name: "slow", Kind: "sloweviction"}
	dbA, err := mgr.Named(context.Background(), "appA", cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	resCh := make(chan error, 1)
	go func() {
		_, qerr := dbA.Query(context.Background(), "SELECT 1")
		resCh <- qerr
	}()
	time.Sleep(30 * time.Millisecond)

	closeErr := make(chan error, 1)
	go func() {
		closeErr <- mgr.Close("appA", "slow")
	}()

	select {
	case qerr := <-resCh:
		if qerr != nil {
			t.Fatalf("Close() must not kill an in-flight query out from under its caller: %v", qerr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight query never returned")
	}
	if err := <-closeErr; err != nil {
		t.Fatalf("close: %v", err)
	}
}
