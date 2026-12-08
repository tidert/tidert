package runtime_test

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runtimepkg "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/turn"
	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

func buildBenchApp() *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: "bench-app"},
		Definition: &schema.AppDefinition{
			Agents: []schema.Agent{{
				ID:           "primary",
				Brain:        schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
				SystemPrompt: "you are helpful",
			}},
		},
		BundleDir: "/tmp/bench-app",
	}
}

func newBenchEngine(apps runtimepkg.AppLookup, sess runtimepkg.SessionAccess, lc runtimepkg.LLMChat, pool *turn.Pool) *runtimepkg.Engine {
	return &runtimepkg.Engine{
		Apps:     apps,
		Sessions: sess,
		LLM:      lc,
		Pool:     pool,
		IDGen:    benchIDGen(),
		Logger:   slog.New(slog.NewTextHandler(discardWriter{}, &slog.HandlerOptions{Level: slog.LevelError + 1})),
	}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func benchIDGen() turn.IDGen {
	var n uint64
	return func() string {
		v := atomic.AddUint64(&n, 1)
		return fmt.Sprintf("turn-%d", v)
	}
}

func benchPool() *turn.Pool { return turn.NewPool(turn.PoolConfig{}) }

type concResult struct {
	N          int
	Wall       time.Duration
	Throughput float64
	P50, P99   time.Duration
	Errors     int
	HeapMB     uint64
	Goroutines int
}

func runConcurrent(b *testing.B, n int, poolCap int) concResult {
	b.Helper()
	app := buildBenchApp()
	apps := &stubApps{app: app}
	llmStub := &stubLLM{resp: &llm.ChatResponse{Content: "ok", Model: "x"}}
	pool := turn.NewPool(turn.PoolConfig{GlobalCap: poolCap, PerAppCap: poolCap, PerUserCap: poolCap})

	latencies := make([]time.Duration, n)
	var errCount atomic.Int32

	sessions := make([]*stubSessions, n)
	for i := 0; i < n; i++ {
		sessions[i] = &stubSessions{
			state:     sessionstore.NewSessionState(fmt.Sprintf("s-%d", i)),
			appendSeq: 1,
		}
	}

	debug.FreeOSMemory()
	var mem0 runtime.MemStats
	runtime.ReadMemStats(&mem0)

	start := time.Now()
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			ge := newBenchEngine(apps, sessions[i], llmStub, pool)
			t0 := time.Now()
			_, err := ge.Run(context.Background(), runtimepkg.TurnInput{
				AppID:     "bench-app",
				SessionID: fmt.Sprintf("s-%d", i),
				UserID:    fmt.Sprintf("u-%d", i%100),
			})
			latencies[i] = time.Since(t0)
			if err != nil {
				errCount.Add(1)
			}
		}(i)
	}
	wg.Wait()
	wall := time.Since(start)

	var mem1 runtime.MemStats
	runtime.ReadMemStats(&mem1)

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p50 := latencies[len(latencies)/2]
	p99 := latencies[(len(latencies)*99)/100]

	return concResult{
		N:          n,
		Wall:       wall,
		Throughput: float64(n) / wall.Seconds(),
		P50:        p50,
		P99:        p99,
		Errors:     int(errCount.Load()),
		HeapMB:     (mem1.HeapAlloc - mem0.HeapAlloc) / 1024 / 1024,
		Goroutines: runtime.NumGoroutine(),
	}
}

type slowLLM struct {
	delay time.Duration
}

func (s *slowLLM) Chat(ctx context.Context, _ *llm.ChatRequest) (*llm.ChatResponse, error) {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &llm.ChatResponse{Content: "ok", Model: "x"}, nil
}

func runConcurrentRealistic(b *testing.B, n int, poolCap int, llmDelay time.Duration) concResult {
	b.Helper()
	app := buildBenchApp()
	apps := &stubApps{app: app}
	llmStub := &slowLLM{delay: llmDelay}
	pool := turn.NewPool(turn.PoolConfig{GlobalCap: poolCap, PerAppCap: poolCap, PerUserCap: poolCap})

	latencies := make([]time.Duration, n)
	var errCount atomic.Int32

	sessions := make([]*stubSessions, n)
	for i := 0; i < n; i++ {
		sessions[i] = &stubSessions{
			state:     sessionstore.NewSessionState(fmt.Sprintf("s-%d", i)),
			appendSeq: 1,
		}
	}

	debug.FreeOSMemory()
	var mem0 runtime.MemStats
	runtime.ReadMemStats(&mem0)

	start := time.Now()
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			ge := newBenchEngine(apps, sessions[i], llmStub, pool)
			t0 := time.Now()
			_, err := ge.Run(context.Background(), runtimepkg.TurnInput{
				AppID:     "bench-app",
				SessionID: fmt.Sprintf("s-%d", i),
				UserID:    fmt.Sprintf("u-%d", i%100),
			})
			latencies[i] = time.Since(t0)
			if err != nil {
				errCount.Add(1)
			}
		}(i)
	}
	wg.Wait()
	wall := time.Since(start)

	var mem1 runtime.MemStats
	runtime.ReadMemStats(&mem1)

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	return concResult{
		N:          n,
		Wall:       wall,
		Throughput: float64(n) / wall.Seconds(),
		P50:        latencies[len(latencies)/2],
		P99:        latencies[(len(latencies)*99)/100],
		Errors:     int(errCount.Load()),
		HeapMB:     (mem1.HeapAlloc - mem0.HeapAlloc) / 1024 / 1024,
		Goroutines: runtime.NumGoroutine(),
	}
}

func BenchmarkConcurrency_Realistic_100msLLM(b *testing.B) {
	b.StopTimer()
	scales := []struct {
		n       int
		poolCap int
	}{
		{100, 16384},
		{1000, 16384},
		{10000, 16384},
		{50000, 65536},
	}
	results := make([]concResult, 0, len(scales))
	for _, s := range scales {
		r := runConcurrentRealistic(b, s.n, s.poolCap, 100*time.Millisecond)
		results = append(results, r)
	}
	b.StartTimer()

	fmt.Println()
	fmt.Println("=== CONCURRENT IN-FLIGHT SESSIONS — 100ms LLM latency ===")
	fmt.Printf("%-8s %-10s %-14s %-12s %-12s %-8s %-10s\n",
		"N", "wall", "throughput", "p50", "p99", "errors", "heapMB")
	for _, r := range results {
		fmt.Printf("%-8d %-10v %-14s %-12v %-12v %-8d %-10d\n",
			r.N, r.Wall.Round(time.Millisecond),
			fmt.Sprintf("%.0f t/s", r.Throughput),
			r.P50.Round(time.Millisecond),
			r.P99.Round(time.Millisecond),
			r.Errors,
			r.HeapMB,
		)
	}
	fmt.Println("=========================================================")
	fmt.Println("Interpretation : with a 100ms LLM round-trip, each user")
	fmt.Println("holds a slot for ~100ms. Throughput ceiling = poolCap × 10/s.")
	fmt.Println("e.g. poolCap=10000 → up to ~100k turns/s sustained.")
	fmt.Println()
}

func BenchmarkConcurrency_RuntimeOnly(b *testing.B) {
	b.StopTimer()
	scales := []struct {
		n       int
		poolCap int
	}{
		{10, 16384},
		{100, 16384},
		{1000, 16384},
		{10000, 16384},
		{50000, 65536},
		{100000, 131072},
	}
	results := make([]concResult, 0, len(scales))
	for _, s := range scales {
		r := runConcurrent(b, s.n, s.poolCap)
		results = append(results, r)
	}
	b.StartTimer()

	fmt.Println()
	fmt.Println("=== CONCURRENT SESSIONS — runtime ceiling (no-op LLM) ===")
	fmt.Printf("%-8s %-10s %-14s %-10s %-10s %-8s %-10s\n",
		"N", "wall", "throughput", "p50", "p99", "errors", "heapMB")
	for _, r := range results {
		fmt.Printf("%-8d %-10v %-14s %-10v %-10v %-8d %-10d\n",
			r.N, r.Wall.Round(time.Millisecond),
			fmt.Sprintf("%.0f t/s", r.Throughput),
			r.P50.Round(time.Microsecond),
			r.P99.Round(time.Microsecond),
			r.Errors,
			r.HeapMB,
		)
	}
	fmt.Println("=========================================================")
	fmt.Println()
}
