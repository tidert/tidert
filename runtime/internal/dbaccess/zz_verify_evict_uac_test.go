package dbaccess

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func verifyPGURL() string {
	if u := os.Getenv("PGVEC_URL"); u != "" {
		return u
	}
	return os.Getenv("PG_CHAOS_URL")
}

func TestVerify_LRU_EvictionUseAfterClose(t *testing.T) {
	url := verifyPGURL()
	if url == "" {
		t.Skip("set PGVEC_URL")
	}
	ctx := context.Background()
	mgr := NewManager(1, 30*time.Minute)
	defer mgr.Shutdown()
	cfg := ConnConfig{Name: "prod", Kind: "postgres", DSN: url, Security: SecurityPolicy{Mode: "read_only"}}

	dbA, err := mgr.Named(ctx, "appA", cfg)
	if err != nil {
		t.Fatalf("appA open: %v", err)
	}
	if _, err := dbA.Query(ctx, "SELECT 1"); err != nil {
		t.Fatalf("appA baseline: %v", err)
	}
	t.Logf("appA pool size before appB open: %d", len(mgr.conns))

	if _, err := mgr.Named(ctx, "appB", cfg); err != nil {
		t.Fatalf("appB open: %v", err)
	}
	t.Logf("pool size after appB open: %d (max=1)", len(mgr.conns))

	_, qerr := dbA.Query(ctx, "SELECT 1")
	t.Logf("appA query AFTER appB opened: err=%v", qerr)
	if qerr == nil {
		t.Fatalf("NO REPRO: appA query succeeded after appB open")
	}
	if !strings.Contains(strings.ToLower(qerr.Error()), "closed") {
		t.Fatalf("REPRO but unexpected error (not 'closed'): %v", qerr)
	}
	t.Logf("REPRODUCED: appA's live conn use-after-close: %v", qerr)
}

func TestVerify_TTL_EvictionUseAfterClose(t *testing.T) {
	url := verifyPGURL()
	if url == "" {
		t.Skip("set PGVEC_URL")
	}
	ctx := context.Background()
	mgr := NewManager(256, 50*time.Millisecond)
	defer mgr.Shutdown()
	cfg := ConnConfig{Name: "prod", Kind: "postgres", DSN: url, Security: SecurityPolicy{Mode: "read_only"}}

	dbA, err := mgr.Named(ctx, "appA", cfg)
	if err != nil {
		t.Fatalf("appA open: %v", err)
	}
	time.Sleep(120 * time.Millisecond)

	if _, err := mgr.Named(ctx, "appB", cfg); err != nil {
		t.Fatalf("appB open: %v", err)
	}
	t.Logf("pool size after appB open (A should be TTL-evicted): %d", len(mgr.conns))

	_, qerr := dbA.Query(ctx, "SELECT 1")
	t.Logf("appA query AFTER TTL eviction: err=%v", qerr)
	if qerr == nil {
		t.Fatalf("NO REPRO via TTL: appA query succeeded")
	}
	t.Logf("REPRODUCED via TTL: %v", qerr)
}

func TestVerify_ClosedHandle_QueryFails(t *testing.T) {
	url := verifyPGURL()
	if url == "" {
		t.Skip("set PGVEC_URL")
	}
	ctx := context.Background()
	mgr := NewManager(256, 30*time.Minute)
	defer mgr.Shutdown()
	cfg := ConnConfig{Name: "x", Kind: "postgres", DSN: url, Security: SecurityPolicy{Mode: "read_only"}}
	db, err := mgr.Named(ctx, "app", cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = db.Close()
	_, qerr := db.Query(ctx, "SELECT 1")
	t.Logf("query on Closed handle: err=%v", qerr)
	if qerr == nil {
		t.Fatalf("expected error querying closed handle")
	}
}
