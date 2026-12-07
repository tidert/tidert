package bifrost

import (
	"testing"
)

var sink any

func BenchmarkRouteInfoPool(b *testing.B) {
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		var local any
		for pb.Next() {
			r := acquireRouteInfo(true, "sk-test", "", "")
			local = r
			releaseRouteInfo(r)
		}
		sink = local
	})
}

func BenchmarkRouteInfoFreshAlloc(b *testing.B) {
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		var local any
		for pb.Next() {
			r := &routeInfo{BYOK: true, APIKey: "sk-test"}
			local = r
		}
		sink = local
	})
}
