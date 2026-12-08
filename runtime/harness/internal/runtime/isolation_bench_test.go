package runtime_test

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	runtimepkg "github.com/fluxrt/fluxrt/runtime/harness/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/harness/internal/runtime/turn"
	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

type isoResult struct {
	Label   string
	FastP50 time.Duration
	FastP99 time.Duration
	FastErr int
}

func runIsolationScenario(b *testing.B, label string,
	pool *turn.Pool,
	noisyN int, noisyApp, noisyUser string, noisyLLMDelay time.Duration,
	fastN int, fastApp, fastUser string, fastLLMDelay time.Duration,
) isoResult {
	b.Helper()
	noisyAppDef := buildAppWithID(noisyApp)
	fastAppDef := buildAppWithID(fastApp)
	apps := &multiApps{m: map[string]*appmgr.RuntimeApp{
		noisyApp: noisyAppDef,
		fastApp:  fastAppDef,
	}}

	noisyLLM := &slowLLM{delay: noisyLLMDelay}
	fastLLM := &slowLLM{delay: fastLLMDelay}

	fastLatencies := make([]time.Duration, fastN)
	var fastErrCount int
	var mu sync.Mutex

	var wg sync.WaitGroup

	wg.Add(noisyN)
	for i := 0; i < noisyN; i++ {
		go func(i int) {
			defer wg.Done()
			sess := &stubSessions{state: sessionstore.NewSessionState(fmt.Sprintf("noisy-%d", i)), appendSeq: 1}
			ge := newBenchEngine(apps, sess, noisyLLM, pool)
			_, _ = ge.Run(context.Background(), runtimepkg.TurnInput{
				AppID: noisyApp, SessionID: fmt.Sprintf("noisy-%d", i), UserID: noisyUser,
			})
		}(i)
	}

	time.Sleep(2 * time.Millisecond)

	wg.Add(fastN)
	for i := 0; i < fastN; i++ {
		go func(i int) {
			defer wg.Done()
			sess := &stubSessions{state: sessionstore.NewSessionState(fmt.Sprintf("fast-%d", i)), appendSeq: 1}
			ge := newBenchEngine(apps, sess, fastLLM, pool)
			t0 := time.Now()
			_, err := ge.Run(context.Background(), runtimepkg.TurnInput{
				AppID: fastApp, SessionID: fmt.Sprintf("fast-%d", i), UserID: fastUser,
			})
			lat := time.Since(t0)
			mu.Lock()
			fastLatencies[i] = lat
			if err != nil {
				fastErrCount++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	sort.Slice(fastLatencies, func(i, j int) bool { return fastLatencies[i] < fastLatencies[j] })
	return isoResult{
		Label:   label,
		FastP50: fastLatencies[len(fastLatencies)/2],
		FastP99: fastLatencies[(len(fastLatencies)*99)/100],
		FastErr: fastErrCount,
	}
}

func buildAppWithID(id string) *appmgr.RuntimeApp {
	return &appmgr.RuntimeApp{
		Meta: &appmgr.App{AppID: id},
		Definition: &schema.AppDefinition{
			Agents: []schema.Agent{{
				ID:    "primary",
				Brain: schema.Brain{Provider: "openai", Model: "gpt-4o-mini"},
			}},
		},
		BundleDir: "/tmp/" + id,
	}
}

type multiApps struct {
	m map[string]*appmgr.RuntimeApp
}

func (m *multiApps) Get(_ context.Context, id string) (*appmgr.RuntimeApp, error) {
	a, ok := m.m[id]
	if !ok {
		return nil, fmt.Errorf("app not found: %s", id)
	}
	return a, nil
}

func BenchmarkIsolation_AppBoundary(b *testing.B) {
	b.StopTimer()

	pool := turn.NewPool(turn.PoolConfig{GlobalCap: 200, PerAppCap: 100, PerUserCap: 100})

	baseline := runIsolationScenario(b, "baseline_alone",
		pool,
		0, "noisy-app", "u-noisy", 0,
		100, "fast-app", "u-fast", 5*time.Millisecond,
	)

	contended := runIsolationScenario(b, "noisy_peer_1000x500ms",
		pool,
		1000, "noisy-app", "u-noisy", 500*time.Millisecond,
		100, "fast-app", "u-fast", 5*time.Millisecond,
	)

	b.StartTimer()

	fmt.Println()
	fmt.Println("=== ISOLATION : noisy APP vs fast APP ===")
	fmt.Println("pool: GlobalCap=200 PerAppCap=100 PerUserCap=100")
	fmt.Printf("%-30s %-12s %-12s %-8s\n", "scenario", "fast p50", "fast p99", "errors")
	fmt.Printf("%-30s %-12v %-12v %-8d\n", baseline.Label, baseline.FastP50.Round(time.Millisecond), baseline.FastP99.Round(time.Millisecond), baseline.FastErr)
	fmt.Printf("%-30s %-12v %-12v %-8d\n", contended.Label, contended.FastP50.Round(time.Millisecond), contended.FastP99.Round(time.Millisecond), contended.FastErr)
	delta := contended.FastP99 - baseline.FastP99
	pct := 100.0 * float64(delta) / float64(baseline.FastP99)
	fmt.Printf("p99 degradation : %v (%.1f%%)\n", delta.Round(time.Millisecond), pct)
	fmt.Println("=========================================")
	fmt.Println()
}

func BenchmarkIsolation_UserBoundary(b *testing.B) {
	b.StopTimer()

	pool := turn.NewPool(turn.PoolConfig{GlobalCap: 200, PerAppCap: 200, PerUserCap: 50})

	baseline := runIsolationScenario(b, "baseline_alone",
		pool,
		0, "shared-app", "u-noisy", 0,
		100, "shared-app", "u-fast", 5*time.Millisecond,
	)

	contended := runIsolationScenario(b, "noisy_user_1000x500ms",
		pool,
		1000, "shared-app", "u-noisy", 500*time.Millisecond,
		100, "shared-app", "u-fast", 5*time.Millisecond,
	)

	b.StartTimer()

	fmt.Println()
	fmt.Println("=== ISOLATION : noisy USER vs fast USER (same app) ===")
	fmt.Println("pool: GlobalCap=200 PerAppCap=200 PerUserCap=50")
	fmt.Printf("%-30s %-12s %-12s %-8s\n", "scenario", "fast p50", "fast p99", "errors")
	fmt.Printf("%-30s %-12v %-12v %-8d\n", baseline.Label, baseline.FastP50.Round(time.Millisecond), baseline.FastP99.Round(time.Millisecond), baseline.FastErr)
	fmt.Printf("%-30s %-12v %-12v %-8d\n", contended.Label, contended.FastP50.Round(time.Millisecond), contended.FastP99.Round(time.Millisecond), contended.FastErr)
	delta := contended.FastP99 - baseline.FastP99
	pct := 100.0 * float64(delta) / float64(baseline.FastP99)
	fmt.Printf("p99 degradation : %v (%.1f%%)\n", delta.Round(time.Millisecond), pct)
	fmt.Println("======================================================")
	fmt.Println()
}

func BenchmarkIsolation_SameUser_DifferentSessions(b *testing.B) {
	b.StopTimer()

	pool := turn.NewPool(turn.PoolConfig{GlobalCap: 500, PerAppCap: 500, PerUserCap: 200})

	baseline := runIsolationScenario(b, "fast_only_99_sessions",
		pool,
		0, "shared-app", "u-1", 0,
		99, "shared-app", "u-1", 5*time.Millisecond,
	)

	contended := runIsolationScenario(b, "1_slow_99_fast_same_user",
		pool,
		1, "shared-app", "u-1", 10*time.Second,
		99, "shared-app", "u-1", 5*time.Millisecond,
	)

	b.StartTimer()

	fmt.Println()
	fmt.Println("=== STRICT TEST : same user, 1 slow session + 99 fast ===")
	fmt.Println("pool: GlobalCap=500 PerAppCap=500 PerUserCap=200")
	fmt.Printf("%-30s %-12s %-12s %-8s\n", "scenario", "fast p50", "fast p99", "errors")
	fmt.Printf("%-30s %-12v %-12v %-8d\n", baseline.Label, baseline.FastP50.Round(time.Millisecond), baseline.FastP99.Round(time.Millisecond), baseline.FastErr)
	fmt.Printf("%-30s %-12v %-12v %-8d\n", contended.Label, contended.FastP50.Round(time.Millisecond), contended.FastP99.Round(time.Millisecond), contended.FastErr)
	delta := contended.FastP99 - baseline.FastP99
	pct := 100.0 * float64(delta) / float64(baseline.FastP99)
	fmt.Printf("p99 degradation : %v (%.1f%%)\n", delta.Round(time.Millisecond), pct)
	fmt.Println("Expected : the 1 slow session must NOT affect the 99 fast ones.")
	fmt.Println("Pass = degradation < 50%.")
	fmt.Println("============================================================")
	fmt.Println()
}

func BenchmarkIsolation_Misconfigured(b *testing.B) {
	b.StopTimer()

	pool := turn.NewPool(turn.PoolConfig{GlobalCap: 200})

	baseline := runIsolationScenario(b, "baseline_alone",
		pool,
		0, "noisy-app", "u-noisy", 0,
		100, "fast-app", "u-fast", 5*time.Millisecond,
	)

	contended := runIsolationScenario(b, "noisy_peer_unbounded",
		pool,
		1000, "noisy-app", "u-noisy", 500*time.Millisecond,
		100, "fast-app", "u-fast", 5*time.Millisecond,
	)

	b.StartTimer()

	fmt.Println()
	fmt.Println("=== ANTI-TEST : isolation WITHOUT tiered caps ===")
	fmt.Println("pool: GlobalCap=200 only (no PerAppCap / PerUserCap)")
	fmt.Printf("%-30s %-12s %-12s %-8s\n", "scenario", "fast p50", "fast p99", "errors")
	fmt.Printf("%-30s %-12v %-12v %-8d\n", baseline.Label, baseline.FastP50.Round(time.Millisecond), baseline.FastP99.Round(time.Millisecond), baseline.FastErr)
	fmt.Printf("%-30s %-12v %-12v %-8d\n", contended.Label, contended.FastP50.Round(time.Millisecond), contended.FastP99.Round(time.Millisecond), contended.FastErr)
	delta := contended.FastP99 - baseline.FastP99
	pct := 100.0 * float64(delta) / float64(baseline.FastP99)
	fmt.Printf("p99 degradation : %v (%.1f%%) ← noisy CAN starve fast\n", delta.Round(time.Millisecond), pct)
	fmt.Println("==================================================")
	fmt.Println()
}
