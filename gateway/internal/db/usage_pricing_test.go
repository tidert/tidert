package db

import "testing"

func TestUsagePricing_ReadsTheMarginOfTheCall(t *testing.T) {
	e := UsageEvent{TotalCostUSD: 0.012, UpstreamCostUSD: 0.01, CostBreakdown: map[string]any{"openai": map[string]any{
		"total_usd": 0.012, "upstream_usd": 0.01, "markup_percent": 20.0, "source": "provider",
	}}}
	p := e.Pricing()
	if p.MarkupPercent != 20 || p.Source != "provider" || p.MarginUSD < 0.00199 || p.MarginUSD > 0.00201 {
		t.Fatalf("%+v", p)
	}
	bare := UsageEvent{TotalCostUSD: 0.01, UpstreamCostUSD: 0.01}.Pricing()
	if bare.MarkupPercent != 0 || bare.Source != "" || bare.MarginUSD != 0 {
		t.Fatalf("a call without a breakdown has no margin: %+v", bare)
	}
}
