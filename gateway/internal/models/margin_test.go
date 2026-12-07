package models

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

func TestChargeFor_CostMultiplierAndMargin(t *testing.T) {
	m := Model{CostPer1KInput: 0.0025, CostPer1KOutput: 0.01, TokenMultiplier: 1, PricingSource: "auto"}
	list := (1000*0.0025 + 100*0.01) / 1000

	c := m.ChargeFor(Usage{PromptTokens: 1000, CompletionTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 0, AudioSeconds: 0}, 0)
	if !near(c.Upstream, list) || !near(c.Billed, list) || c.Source != "price_list" {
		t.Fatalf("no reported cost, no margin: %+v", c)
	}

	c = m.ChargeFor(Usage{PromptTokens: 1000, CompletionTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 0, AudioSeconds: 0}, 0.004)
	if !near(c.Upstream, 0.004) || !near(c.Billed, 0.004) || c.Source != "provider" || !near(c.ListPrice, list) {
		t.Fatalf("the reported cost is billed: %+v", c)
	}

	twenty := 20.0
	m.MarkupPercent = &twenty
	c = m.ChargeFor(Usage{PromptTokens: 1000, CompletionTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 0, AudioSeconds: 0}, 0.004)
	if !near(c.Upstream, 0.004) || !near(c.Billed, 0.0048) {
		t.Fatalf("a 20%% margin on the reported cost: %+v", c)
	}

	m.PricingSource = "price_list"
	c = m.ChargeFor(Usage{PromptTokens: 1000, CompletionTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 0, AudioSeconds: 0}, 0.004)
	if !near(c.Upstream, 0.004) || !near(c.Billed, list*1.2) || c.Source != "price_list" {
		t.Fatalf("the developer's own prices win, the real cost is kept: %+v", c)
	}

	m.PricingSource, m.MarkupPercent, m.TokenMultiplier = "auto", nil, 2
	SetDefaultMarkupPercent(10)
	defer SetDefaultMarkupPercent(0)
	c = m.ChargeFor(Usage{PromptTokens: 1000, CompletionTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 0, AudioSeconds: 0}, 0)
	if !near(c.Upstream, list) || !near(c.Billed, list*2*1.1) || c.MarkupPercent != 10 {
		t.Fatalf("the multiplier and the default margin apply to the price list, the cost does not: %+v", c)
	}

	zero := 0.0
	m.MarkupPercent = &zero
	if c = m.ChargeFor(Usage{PromptTokens: 1000, CompletionTokens: 100, CacheReadTokens: 0, CacheWriteTokens: 0, AudioSeconds: 0}, 0); !near(c.Billed, list*2) {
		t.Fatalf("a model's own 0%% margin overrides the default: %+v", c)
	}
}
