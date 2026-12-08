package dbaccess

import (
	"context"
	"os"
	"testing"
	"time"
)

func chaosPGURL() string {
	if u := os.Getenv("PG_CHAOS_URL"); u != "" {
		return u
	}
	return os.Getenv("PGVEC_URL")
}

func TestChaos_StatementTimeout_SlowQuery(t *testing.T) {
	url := chaosPGURL()
	if url == "" {
		t.Skip("set PGVEC_URL or PG_CHAOS_URL")
	}
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "postgres", DSN: url,
		Security: SecurityPolicy{Mode: "read_only", StatementTimeout: 1500 * time.Millisecond},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	start := time.Now()
	_, qerr := db.Query(ctx, "SELECT pg_sleep(5)")
	elapsed := time.Since(start)
	t.Logf("pg_sleep(5) under 1.5s policy timeout: err=%v elapsed=%v", qerr, elapsed)

	if qerr == nil {
		t.Fatalf("BUG: slow query was NOT cancelled (ran %v)", elapsed)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("timeout did not fire promptly: elapsed=%v (want ~1.5s)", elapsed)
	}
	t.Logf("CONFIRMED: Query path enforces policy StatementTimeout (cancelled at %v).", elapsed)
}

func TestChaos_StatementTimeout_StreamIgnoresPolicy(t *testing.T) {
	url := chaosPGURL()
	if url == "" {
		t.Skip("set PGVEC_URL or PG_CHAOS_URL")
	}
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "postgres", DSN: url,
		Security: SecurityPolicy{Mode: "read_only", StatementTimeout: 1 * time.Second},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	st, ok := db.(Streamer)
	if !ok {
		t.Skip("not a Streamer")
	}

	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	serr := st.QueryStream(cctx, "SELECT pg_sleep(3)", func(Row) error { return nil })
	elapsed := time.Since(start)
	t.Logf("QueryStream pg_sleep(3): policy=1s callerCtx=10s -> err=%v elapsed=%v", serr, elapsed)

	if serr == nil {
		t.Fatalf("QueryStream was NOT cancelled by the 1s policy timeout (ran %v)", elapsed)
	}
	if elapsed >= 2500*time.Millisecond {
		t.Fatalf("QueryStream is not reliably bounded by the policy StatementTimeout (1s): ran %v", elapsed)
	}
}
