package db

type Pricing struct {
	MarkupPercent float64
	Source        string
	MarginUSD     float64
}

func (e UsageEvent) Pricing() Pricing {
	p := Pricing{MarginUSD: e.TotalCostUSD - e.UpstreamCostUSD}
	if len(e.CostBreakdown) != 1 {
		return p
	}
	for _, v := range e.CostBreakdown {
		entry, ok := v.(map[string]any)
		if !ok {
			return p
		}
		if m, ok := entry["markup_percent"].(float64); ok {
			p.MarkupPercent = m
		}
		if s, ok := entry["source"].(string); ok {
			p.Source = s
		}
	}
	return p
}
