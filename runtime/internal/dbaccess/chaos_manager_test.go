package dbaccess

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestChaos_Manager_EvictionUseAfterClose(t *testing.T) {
	url := chaosPGURL()
	if url == "" {
		t.Skip("set PGVEC_URL or PG_CHAOS_URL")
	}
	ctx := context.Background()
	mgr := NewManager(1, 30*time.Minute)
	defer mgr.Shutdown()

	cfg := ConnConfig{Name: "prod", Kind: "postgres", DSN: url,
		Security: SecurityPolicy{Mode: "read_only"}}

	dbA, err := mgr.Named(ctx, "appA", cfg)
	if err != nil {
		t.Fatalf("appA open: %v", err)
	}
	if _, err := dbA.Query(ctx, "SELECT 1"); err != nil {
		t.Fatalf("appA baseline query: %v", err)
	}

	if _, err := mgr.Named(ctx, "appB", cfg); err != nil {
		t.Fatalf("appB open: %v", err)
	}

	_, qerr := dbA.Query(ctx, "SELECT 1")
	t.Logf("appA query AFTER appB evicted it: err=%v", qerr)
	if qerr == nil {
		t.Fatalf("UNEXPECTED: appA query succeeded; eviction did not close A's conn (pool bound not hit?)")
	}
	if !strings.Contains(strings.ToLower(qerr.Error()), "closed") {
		t.Logf("NOTE: error is not the expected 'closed' string but A's conn was evicted: %v", qerr)
	}
	t.Logf("CONFIRMED CROSS-APP USE-AFTER-CLOSE: app B opening a connection closed app A's in-use connection (Manager has no refcount). In the database module the shared Manager spans ALL apps, so one app exceeding the pool bound (or a TTL expiry mid-use) breaks another app's live query: %v", qerr)
}

func TestChaos_Manager_ConcurrentNamed_DoubleOpen(t *testing.T) {
	url := chaosPGURL()
	if url == "" {
		t.Skip("set PGVEC_URL or PG_CHAOS_URL")
	}
	ctx := context.Background()
	mgr := NewManager(256, 30*time.Minute)
	defer mgr.Shutdown()
	cfg := ConnConfig{Name: "shared", Kind: "postgres", DSN: url,
		Security: SecurityPolicy{Mode: "read_only"}}

	const n = 20
	var wg sync.WaitGroup
	handles := make([]DB, n)
	openErrs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			db, err := mgr.Named(ctx, "raceApp", cfg)
			handles[i], openErrs[i] = db, err
		}(i)
	}
	wg.Wait()

	var closed, ok int
	for i := 0; i < n; i++ {
		if openErrs[i] != nil || handles[i] == nil {
			continue
		}
		if _, err := handles[i].Query(ctx, "SELECT 1"); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "closed") {
				closed++
			}
		} else {
			ok++
		}
	}
	t.Logf("RESULT: %d/%d returned handles usable, %d/%d returned an ALREADY-CLOSED handle", ok, n, closed, n)
	if closed > 0 {
		t.Logf("CONFIRMED DOUBLE-OPEN: %d concurrent first-time Named() calls each opened a physical conn; store() kept one and CLOSED the rest, handing closed handles to the racing callers. No single-flight in Manager.Named (manager.go:45-61).", closed)
	} else {
		t.Logf("NOTE: no closed handle observed this run (the race did not interleave); re-run. Code path still lacks single-flight.")
	}
}
