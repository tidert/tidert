//go:build integration

package db_test

import (
	"testing"

	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func TestIntegration_AMediaUsageKeepsItsCostWithoutABreakdown(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	repo := db.NewUsageRepo(pool)
	if err := repo.Insert(ctx, db.UsageEvent{UserID: "u-media", Provider: "fal", Model: "flux", TotalCostUSD: 0.75}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Insert(ctx, db.UsageEvent{UserID: "u-chat", Provider: "openai", Model: "gpt", PromptTokens: 100, CompletionTokens: 20, TotalCostUSD: 0.5,
		CostBreakdown: map[string]any{"openai": map[string]any{"total_usd": 0.5}}}); err != nil {
		t.Fatal(err)
	}
	for user, want := range map[string]float64{"u-media": 0.75, "u-chat": 0.5} {
		var got float64
		if err := pool.QueryRow(ctx, `SELECT total_cost_usd FROM gateway_usage_events WHERE user_id = $1`, user).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s: stored cost %v, want %v", user, got, want)
		}
	}
	var tokens int64
	if err := pool.QueryRow(ctx, `SELECT total_tokens FROM gateway_usage_events WHERE user_id = 'u-chat'`).Scan(&tokens); err != nil || tokens != 120 {
		t.Fatalf("total_tokens is computed from prompt and completion tokens: %d %v", tokens, err)
	}
}
