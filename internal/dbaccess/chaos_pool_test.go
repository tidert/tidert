package dbaccess

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestChaos_SessionTimeout_PoolDependent(t *testing.T) {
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
	st := db.(Streamer)

	const n = 8
	var wg sync.WaitGroup
	durs := make([]time.Duration, n)
	errs := make([]error, n)
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			start := time.Now()
			errs[i] = st.QueryStream(cctx, "SELECT pg_sleep(4)", func(Row) error { return nil })
			durs[i] = time.Since(start)
		}(i)
	}
	wg.Wait()

	var escaped, capped int
	for i := 0; i < n; i++ {
		if durs[i] >= 3500*time.Millisecond {
			escaped++
		} else {
			capped++
		}
		t.Logf("stream[%d]: elapsed=%v err=%v", i, durs[i], errs[i])
	}
	t.Logf("RESULT: %d/%d streams CAPPED by server (~1s), %d/%d ESCAPED to full ~4s", capped, n, escaped, n)
	if escaped > 0 {
		t.Fatalf("%d/%d concurrent streams ran the full ~4s instead of being capped at the policy's 1s: QueryStream's client-side context.WithTimeout regressed", escaped, n)
	}
}
