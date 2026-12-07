package quota

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func BenchmarkAdmitAndRecordManyUsers(b *testing.B) {
	reg := NewRegistry(nil, time.Hour, time.Hour)
	reg.plansLoaded = time.Now()
	def := &Definition{Requests: &Metric{PerDay: &Rule{Limit: 1e12}}, CostUSD: &Metric{PerMonth: &Rule{Limit: 1e12}}}
	const users = 10000
	for i := 0; i < users; i++ {
		seedUser(reg, "u"+strconv.Itoa(i), "p", def)
	}
	e := NewEngine(nil, reg)
	ctx := context.Background()
	var next atomic.Int64
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			u := "u" + strconv.Itoa(int(next.Add(1)%users))
			block, _, release := e.Admit(ctx, u)
			if block != nil {
				b.Fatal("blocked")
			}
			e.Record(u, []Increment{{Metric: "requests", Delta: 1}, {Metric: "cost_usd", Delta: 0.001}, {Metric: "tokens_total", Delta: 500}})
			release()
		}
	})
}
