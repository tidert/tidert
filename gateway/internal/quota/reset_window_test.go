package quota

import (
	"context"
	"testing"
)

func TestResetUserWindow_ARenewalRefillsTheCycleButNotTheDay(t *testing.T) {
	e := syncTestEngine(&Definition{
		Requests: &Metric{PerDay: &Rule{Limit: 10}, PerCycle: &Rule{Limit: 1000}},
	})
	e.Record("u1", []Increment{{Metric: "requests", Delta: 10}})
	if e.CheckBlockSync(context.Background(), "u1") == nil {
		t.Fatal("the day's limit is reached")
	}
	e.ResetUserWindow("u1", "per_cycle")
	counters, _ := e.Snapshot("u1")
	windows := map[string]float64{}
	for _, b := range counters {
		windows[b.Window] = b.Value
	}
	if _, ok := windows["per_cycle"]; ok || windows["per_day"] != 10 {
		t.Fatalf("after a renewal: %v", windows)
	}
	b := e.CheckBlockSync(context.Background(), "u1")
	if b == nil || b.Window != "per_day" {
		t.Fatalf("the day's limit still holds after a renewal: %+v", b)
	}
}
