//go:build integration

package db_test

import (
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/db/dbtest"
)

func BenchmarkUsageWrite(b *testing.B) {
	pool, ctx := dbtest.Open(&testing.T{})
	repo := db.NewUsageRepo(pool)
	ev := db.UsageEvent{UserID: "bench", Provider: "openai", Model: "gpt-4o", PromptTokens: 1000, CompletionTokens: 200, TotalCostUSD: 0.004}
	batch := make([]db.UsageEvent, db.MaxUsageBatch)
	for i := range batch {
		batch[i] = ev
	}
	b.Run("one_by_one", func(b *testing.B) {
		for b.Loop() {
			for range db.MaxUsageBatch {
				if err := repo.Insert(ctx, ev); err != nil {
					b.Fatal(err)
				}
			}
		}
		b.ReportMetric(float64(b.N*db.MaxUsageBatch)/b.Elapsed().Seconds(), "rows/s")
	})
	b.Run("batched", func(b *testing.B) {
		for b.Loop() {
			if err := repo.InsertBatch(ctx, batch); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(b.N*db.MaxUsageBatch)/b.Elapsed().Seconds(), "rows/s")
	})
}
