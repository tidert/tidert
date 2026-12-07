package models

import (
	"math"
	"testing"
)

// Claude Sonnet 4.5 as Anthropic publishes it: $3/$15 per million tokens,
// $6/$22.50 for a request whose input passes 200K tokens, cache reads at a
// tenth of input and cache writes at 1.25x.
func sonnet45() Model {
	return Model{
		CostPer1KInput: 0.003, CostPer1KOutput: 0.015, CostPer1KCacheRead: 0.0003, CostPer1KCacheWrite: 0.00375,
		PriceTiers: []PriceTier{{AboveInputTokens: 200000,
			CostPer1KInput: 0.006, CostPer1KOutput: 0.0225, CostPer1KCacheRead: 0.0006, CostPer1KCacheWrite: 0.0075}},
		CostPerWebSearch: 0.01,
	}
}

func priceIs(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-12 {
		t.Fatalf("%s: %.10f, want %.10f", what, got, want)
	}
}

func TestPricing_ALongPromptIsBilledWholeAtTheTierPrice(t *testing.T) {
	m := sonnet45()
	priceIs(t, "at the threshold", m.ListPrice(Usage{PromptTokens: 200000, CompletionTokens: 1000}), 200*0.003+0.015)
	priceIs(t, "one token over", m.ListPrice(Usage{PromptTokens: 200001, CompletionTokens: 1000}), 200.001*0.006+0.0225)
}

func TestPricing_CachedTokensCountTowardTheTier(t *testing.T) {
	m := sonnet45()
	u := Usage{PromptTokens: 250000, CacheReadTokens: 180000, CacheWriteTokens: 20000, CompletionTokens: 2000}
	priceIs(t, "cached long prompt", m.ListPrice(u), 50*0.006+180*0.0006+20*0.0075+2*0.0225)
}

func TestPricing_TheHighestTierReachedApplies(t *testing.T) {
	m := Model{CostPer1KInput: 1e-3, CostPer1KOutput: 2e-3, PriceTiers: []PriceTier{
		{AboveInputTokens: 500000, CostPer1KInput: 4e-3},
		{AboveInputTokens: 100000, CostPer1KInput: 2e-3},
	}}
	priceIs(t, "between", m.ListPrice(Usage{PromptTokens: 200000}), 200*2e-3)
	priceIs(t, "above both, output kept", m.ListPrice(Usage{PromptTokens: 600000, CompletionTokens: 1000}), 600*4e-3+2e-3)
}

func TestPricing_WebSearchesAreBilledPerSearch(t *testing.T) {
	m := sonnet45()
	priceIs(t, "3 searches", m.ListPrice(Usage{PromptTokens: 1000, CompletionTokens: 100, WebSearches: 3}), 0.003+0.0015+0.03)
	c := m.ChargeFor(Usage{PromptTokens: 1000, CompletionTokens: 100, WebSearches: 3}, 0)
	priceIs(t, "upstream", c.Upstream, 0.0345)
}
