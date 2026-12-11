package routes

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/metrics"
	"github.com/tidert/tidert/gateway/internal/models"
)

func TestAttachCost_FlagsMissingCacheDiscount(t *testing.T) {
	cases := []struct {
		name        string
		event       db.UsageEvent
		model       models.Model
		wantCounted bool
	}{
		{
			"cache priced but zero cache tokens extracted",
			db.UsageEvent{PromptTokens: 1000, CacheReadTokens: 0, CacheWriteTokens: 0},
			models.Model{ProviderSlug: "deepseek", Alias: "deepseek/chat", CostPer1KCacheRead: 0.014},
			true,
		},
		{
			"cache priced and cache tokens present: no flag",
			db.UsageEvent{PromptTokens: 1000, CacheReadTokens: 800, CacheWriteTokens: 0},
			models.Model{ProviderSlug: "deepseek", Alias: "deepseek/chat", CostPer1KCacheRead: 0.014},
			false,
		},
		{
			"cache not priced at all: no flag",
			db.UsageEvent{PromptTokens: 1000, CacheReadTokens: 0, CacheWriteTokens: 0},
			models.Model{ProviderSlug: "openai", Alias: "openai/gpt", CostPer1KCacheRead: 0, CostPer1KCacheWrite: 0},
			false,
		},
		{
			"zero prompt tokens: no flag (nothing to have cached)",
			db.UsageEvent{PromptTokens: 0, CacheReadTokens: 0, CacheWriteTokens: 0},
			models.Model{ProviderSlug: "deepseek", Alias: "deepseek/chat", CostPer1KCacheRead: 0.014},
			false,
		},
		{
			"cache write priced, zero extracted: flagged",
			db.UsageEvent{PromptTokens: 1000, CacheReadTokens: 0, CacheWriteTokens: 0},
			models.Model{ProviderSlug: "anthropic", Alias: "anthropic/claude", CostPer1KCacheWrite: 1.25},
			true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := testutil.ToFloat64(metrics.CacheDiscountMissing.WithLabelValues(c.model.ProviderSlug, c.model.Alias))
			e := c.event
			attachCost(&e, &c.model, 0)
			after := testutil.ToFloat64(metrics.CacheDiscountMissing.WithLabelValues(c.model.ProviderSlug, c.model.Alias))
			gotCounted := after > before
			if gotCounted != c.wantCounted {
				t.Fatalf("counted=%v want=%v (before=%v after=%v)", gotCounted, c.wantCounted, before, after)
			}
		})
	}
}
