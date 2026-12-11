package bifrost

import (
	"context"
	"sync/atomic"
	"testing"

	"golang.org/x/sync/semaphore"

	"github.com/tidert/tidert/runtime/internal/infrastructure/llm"
)

func BenchmarkDispatch_FastPath(b *testing.B) {
	s := &Service{
		admission: semaphore.NewWeighted(16384),
		cfg:       Config{Concurrency: 256, BufferSize: 16384},
	}
	req := &llm.ChatRequest{
		BYOK: true, Provider: "anthropic", Model: "x",
		APIKey:   "sk-test",
		Messages: []llm.ChatMessage{{Role: "user", Content: "ping"}},
	}
	ctx := context.Background()

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := s.admit(ctx); err != nil {
				b.Fatal(err)
			}
			route := acquireRouteInfo(req.BYOK, req.APIKey, req.UserJWT, req.BaseURL)
			_ = route.BYOK
			releaseRouteInfo(route)
			s.admission.Release(1)
		}
	})
}

func BenchmarkDispatch_SaturatedAdmission(b *testing.B) {
	s := &Service{
		admission: semaphore.NewWeighted(64),
		cfg:       Config{BufferSize: 64},
	}
	ctx := context.Background()
	var rejected atomic.Int64

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := s.admit(ctx); err != nil {
				rejected.Add(1)
				continue
			}
			s.admission.Release(1)
		}
	})
	if r := rejected.Load(); r > 0 {
		b.Logf("admissions rejected: %d (expected 0 — ctx never cancels)", r)
	}
}

func BenchmarkDispatch_10KConcurrent(b *testing.B) {
	s := &Service{
		admission: semaphore.NewWeighted(16384),
		cfg:       Config{BufferSize: 16384},
	}
	ctx := context.Background()
	b.SetParallelism(10000 / runtimeGoMaxprocs())
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := s.admit(ctx); err != nil {
				b.Fatal(err)
			}
			s.admission.Release(1)
		}
	})
}

func runtimeGoMaxprocs() int {
	return 16
}
