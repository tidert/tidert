package dbaccess

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestVerify_GuardLetsDoSPayloadsThrough(t *testing.T) {
	ro := SecurityPolicy{Mode: "read_only"}
	payloads := []string{
		"SELECT pg_sleep(30)",
		"SELECT pg_read_file('/etc/passwd')",
		"SELECT pg_ls_dir('/')",
		"SELECT * FROM generate_series(1,1000000) a, generate_series(1,1000000) b",
		"SELECT count(*) FROM pg_class a, pg_class b, pg_class c",
		"SELECT lpad('x', 1000000000)",
	}
	for _, q := range payloads {
		if err := guardStatement(q, ro); err != nil {
			t.Errorf("guard BLOCKED %q (claim says it passes): %v", q, err)
		} else {
			t.Logf("PASS-THROUGH (guard does not block): %q", q)
		}
	}
}

func TestVerify_QueryHasPolicyTimeout(t *testing.T) {
	url := os.Getenv("PGVEC_URL")
	if url == "" {
		t.Skip("set PGVEC_URL")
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

	start := time.Now()
	_, qerr := db.Query(context.Background(), "SELECT pg_sleep(10)")
	elapsed := time.Since(start)
	t.Logf("Query pg_sleep(10), policy=1s, caller ctx=Background -> err=%v elapsed=%v", qerr, elapsed)
	if qerr == nil {
		t.Fatalf("BUG: Query did NOT cancel slow query (ran %v)", elapsed)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("Query policy timeout did not fire promptly: %v", elapsed)
	}
	t.Logf("CONFIRMED: Query enforces policy StatementTimeout independent of caller ctx.")
}

func TestVerify_StreamPolicyTimeout(t *testing.T) {
	url := os.Getenv("PGVEC_URL")
	if url == "" {
		t.Skip("set PGVEC_URL")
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
		t.Fatal("not a Streamer")
	}

	start := time.Now()
	serr := st.QueryStream(context.Background(), "SELECT pg_sleep(8)", func(Row) error { return nil })
	elapsed := time.Since(start)
	t.Logf("QueryStream pg_sleep(8), policy=1s, caller ctx=Background -> err=%v elapsed=%v", serr, elapsed)
	if serr == nil {
		t.Fatalf("QueryStream with no caller ctx deadline was NOT cancelled by the 1s policy timeout (ran %v)", elapsed)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("QueryStream is not bounded by the policy StatementTimeout: ran %v with only context.Background() as caller ctx", elapsed)
	}
}
