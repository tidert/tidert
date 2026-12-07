package quota

import "testing"

func TestMerge_AnOverrideChangesEveryWindowItNames(t *testing.T) {
	base := &Definition{CostUSD: &Metric{PerCycle: &Rule{Limit: 10}, PerDay: &Rule{Limit: 1}}}
	ov := &Definition{CostUSD: &Metric{PerCycle: &Rule{Limit: 50}}}
	got := mergeDefs(base, ov)
	if got.CostUSD.PerCycle.Limit != 50 || got.CostUSD.PerDay.Limit != 1 {
		t.Fatalf("per_cycle %v per_day %v", got.CostUSD.PerCycle.Limit, got.CostUSD.PerDay.Limit)
	}
	for name, d := range map[string]*Definition{
		"audio_seconds":  {AudioSeconds: &Metric{PerDay: &Rule{Limit: 99}}},
		"transcriptions": {Transcriptions: &Metric{PerDay: &Rule{Limit: 99}}},
	} {
		m := mergeDefs(&Definition{}, d).MetricByName(name)
		if m == nil || m.PerDay == nil || m.PerDay.Limit != 99 {
			t.Errorf("an override of %s is applied", name)
		}
	}
}

func TestMerge_ExtraUsageAddsToTheBillingCycleToo(t *testing.T) {
	base := &Definition{TokensTotal: &Metric{PerCycle: &Rule{Limit: 1000}, PerMonth: &Rule{Limit: 1000}}}
	extra := &Definition{TokensTotal: &Metric{PerCycle: &Rule{Limit: 500}, PerMonth: &Rule{Limit: 500}}}
	got := addExtraUsage(base, extra)
	if got.TokensTotal.PerCycle.Limit != 1500 || got.TokensTotal.PerMonth.Limit != 1500 {
		t.Fatalf("per_cycle %v per_month %v", got.TokensTotal.PerCycle.Limit, got.TokensTotal.PerMonth.Limit)
	}
	if base.TokensTotal.PerCycle.Limit != 1000 {
		t.Fatal("the plan itself is not changed")
	}
}
