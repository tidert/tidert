package sessionstore

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func setupDurableBus(b *testing.B) (*Bus, func()) {
	b.Helper()
	paths := NewPaths(b.TempDir())
	flusher, err := NewDiskFlusher(DiskFlusherConfig{
		Paths:            paths,
		NumShards:        8,
		QueueCapPerShard: 8192,
		BatchMax:         500,
		FlushInterval:    2 * time.Millisecond,
		FDCachePerShard:  64,
		PerSidQuotaPct:   80,
		Fsync:            true,
	})
	if err != nil {
		b.Fatal(err)
	}
	if err := flusher.Start(); err != nil {
		b.Fatal(err)
	}
	bus, err := NewBus(BusConfig{
		Paths:               paths,
		Flusher:             flusher,
		EvictionInterval:    1 * time.Hour,
		StateIdleEvictAfter: 1 * time.Hour,
	})
	if err != nil {
		b.Fatal(err)
	}
	if err := bus.Start(context.Background()); err != nil {
		b.Fatal(err)
	}
	return bus, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		bus.Stop(ctx)
		flusher.Stop(ctx)
	}
}

func toolResultEvent(i int) Event {
	return Event{
		Type: EventToolResult,
		Tool: &ToolPayload{CallID: fmt.Sprintf("call-%d", i), Status: "completed", Output: "ok"},
	}
}

func BenchmarkPersistToolResults_SerialDurable(b *testing.B) {
	for _, n := range []int{1, 4, 8, 16} {
		b.Run(fmt.Sprintf("tools=%d", n), func(b *testing.B) {
			bus, cleanup := setupDurableBus(b)
			defer cleanup()
			ctx := context.Background()
			sid := "persist-bench"
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				for k := 0; k < n; k++ {
					ev := toolResultEvent(k)
					ev.SessionID = sid
					if _, err := bus.AppendDurable(ctx, ev); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func BenchmarkPersistToolResults_BatchDurable(b *testing.B) {
	for _, n := range []int{1, 4, 8, 16} {
		b.Run(fmt.Sprintf("tools=%d", n), func(b *testing.B) {
			bus, cleanup := setupDurableBus(b)
			defer cleanup()
			ctx := context.Background()
			sid := "persist-bench"
			evs := make([]Event, n)
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				for k := 0; k < n; k++ {
					evs[k] = toolResultEvent(k)
					evs[k].SessionID = sid
				}
				if _, err := bus.AppendDurableBatch(ctx, evs); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkAppendDurable_OneWriter(b *testing.B) {
	bus, stop := setupDurableBus(b)
	defer stop()
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := bus.AppendDurable(ctx, msgEvent("s-alone", "x")); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppendDurable_ManyWritersOneSession(b *testing.B) {
	bus, stop := setupDurableBus(b)
	defer stop()
	ctx := context.Background()
	b.SetParallelism(16)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := bus.AppendDurable(ctx, msgEvent("s-shared", "x")); err != nil {
				b.Error(err)
				return
			}
		}
	})
}
