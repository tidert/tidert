//go:build integration

package usage

import (
	"context"
	"fmt"
	"testing"

	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func countEvents(t *testing.T, pool *db.Pool, user string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM gateway_usage_events WHERE user_id = $1`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRecorder_EveryQueuedEventIsWrittenBeforeShutdownReturns(t *testing.T) {
	pool, _ := dbtest.Open(t)
	r := NewRecorder(db.NewUsageRepo(pool), 2, 5000)
	for i := 0; i < 3000; i++ {
		r.Record(db.UsageEvent{UserID: "drain", Provider: "p", Model: "m", PromptTokens: i, TotalCostUSD: 0.001})
	}
	r.Shutdown()
	if n := countEvents(t, pool, "drain"); n != 3000 || r.Drops() != 0 {
		t.Fatalf("written %d of 3000, dropped %d", n, r.Drops())
	}
}

func TestRecorder_RecordAfterShutdownNeitherPanicsNorBlocks(t *testing.T) {
	pool, _ := dbtest.Open(t)
	r := NewRecorder(db.NewUsageRepo(pool), 2, 10)
	r.Shutdown()
	r.Record(db.UsageEvent{UserID: "late", Model: "m"})
	if r.Drops() != 1 {
		t.Fatalf("a late event is counted as dropped: %d", r.Drops())
	}
}

func TestUsageRepo_ABatchWritesExactlyWhatSingleInsertsWrite(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	repo := db.NewUsageRepo(pool)
	s := func(v string) *string { return &v }
	status := 429
	events := make([]db.UsageEvent, 0, 40)
	for i := 0; i < 40; i++ {
		e := db.UsageEvent{UserID: "single", RunID: s(fmt.Sprint("run", i)), AgentID: s("agent"), AgentRole: s("worker"), AppID: s("app"),
			ExternalSID: s("sid"), Provider: "openai", Model: "gpt-4o", Kind: "chat", PromptTokens: 100 + i, CompletionTokens: 7,
			CacheReadTokens: 3, CacheWriteTokens: 2, AudioSeconds: 1.5, LatencyMS: int64(40 + i), TotalCostUSD: 0.0123,
			ServedBy: "cred-1", Attempts: 2, FailoverTrail: []string{"a", "b"}, TruncatedDropped: 1, CacheHit: i%2 == 0,
			EffectiveTokensTotal: 107 + i}
		if i%3 == 0 {
			e.ErrorClass, e.ErrorCode, e.UpstreamStatus, e.ErrorDetail = s("upstream_error"), s("rate_limit"), &status, s("slow down \"now\" é")
		}
		events = append(events, e)
	}
	for _, e := range events {
		if err := repo.Insert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	batch := make([]db.UsageEvent, len(events))
	for i, e := range events {
		e.UserID = "batch"
		batch[i] = e
	}
	if err := repo.InsertBatch(ctx, batch); err != nil {
		t.Fatal(err)
	}
	cols := `run_id, agent_id, agent_role, app_id, external_sid, api_key_id, provider, model, kind, prompt_tokens, completion_tokens,
		cache_read_tokens, cache_write_tokens, audio_seconds, latency_ms, CAST(cost_breakdown AS TEXT), total_cost_usd, error_class,
		served_by, attempts, CAST(failover_trail AS TEXT), truncated_dropped, cache_hit, effective_tokens_total, error_code,
		upstream_status, error_detail, end_user, project_account`
	read := func(user string) []string {
		rows, err := pool.Query(ctx, `SELECT `+cols+` FROM gateway_usage_events WHERE user_id = $1 ORDER BY run_id`, user)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			vals, err := rows.Values()
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(vals...))
		}
		return out
	}
	single, batched := read("single"), read("batch")
	if len(single) != 40 || len(batched) != 40 {
		t.Fatalf("rows %d and %d", len(single), len(batched))
	}
	for i := range single {
		if single[i] != batched[i] {
			t.Fatalf("row %d differs:\nsingle %s\nbatch  %s", i, single[i], batched[i])
		}
	}
}
