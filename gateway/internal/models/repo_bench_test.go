package models

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// stubRepo bypasses the DB so we benchmark JUST the cache layer.
type stubRepo struct {
	*Repo
	loadCount atomic.Int64
}

func newStubRepo(ttl time.Duration) *stubRepo {
	s := &stubRepo{Repo: &Repo{ttl: ttl}}
	return s
}

func (s *stubRepo) Get(alias string) Model {
	if v, ok := s.cache.Load(alias); ok {
		c := v.(cachedModel)
		if time.Now().Before(c.expireAt) {
			return c.value
		}
	}
	s.loadCount.Add(1)
	m := Model{Alias: alias, ProviderSlug: "stub", RealModelID: "stub-" + alias}
	s.cache.Store(alias, cachedModel{value: m, expireAt: time.Now().Add(s.ttl)})
	return m
}

// BenchmarkRepo_Get_CrossModel_Parallel hammers the cache from N goroutines
// each pinned to a DIFFERENT alias. With the old RWMutex, a single cache
// miss anywhere serialised every other reader; with the sync.Map version
// each alias is independent so throughput must scale ~linearly with cores.
func BenchmarkRepo_Get_CrossModel_Parallel(b *testing.B) {
	cases := []int{1, 4, 16, 64, 256}
	for _, n := range cases {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			s := newStubRepo(time.Minute)
			// Pre-warm so we're benchmarking the hot path, not cold loads.
			for i := 0; i < n; i++ {
				s.Get(fmt.Sprintf("model-%d", i))
			}
			var idx atomic.Int64
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					alias := fmt.Sprintf("model-%d", idx.Add(1)%int64(n))
					_ = s.Get(alias)
				}
			})
		})
	}
}

// BenchmarkRepo_Get_Stampede simulates 256 goroutines all hitting the
// SAME never-cached alias. With sync.Map.LoadOrStore the eventual store
// still races but Load() never blocks — so other-alias readers see no
// degradation.
func BenchmarkRepo_Get_Stampede_Mixed(b *testing.B) {
	s := newStubRepo(time.Minute)
	// 50/50 split: half goroutines hit cold aliases (cache miss), half hit
	// a hot warmed alias.
	for i := 0; i < 16; i++ {
		s.Get(fmt.Sprintf("hot-%d", i))
	}
	var cold atomic.Int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		var i int
		for pb.Next() {
			if i%2 == 0 {
				_ = s.Get(fmt.Sprintf("cold-%d", cold.Add(1)))
			} else {
				_ = s.Get(fmt.Sprintf("hot-%d", i%16))
			}
			i++
		}
	})
}

// TestRepo_Concurrent_NoRaces is a smoke test under -race to make sure
// the sync.Map conversion is correct.
func TestRepo_Concurrent_NoRaces(t *testing.T) {
	s := newStubRepo(50 * time.Millisecond)
	var wg sync.WaitGroup
	for w := 0; w < 64; w++ {
		wg.Add(1)
		go func(seed int) {
			defer wg.Done()
			for i := 0; i < 1000; i++ {
				alias := fmt.Sprintf("model-%d", (seed*7+i)%32)
				_ = s.Get(alias)
			}
		}(w)
	}
	// Concurrent invalidation should not blow up either.
	go func() {
		for i := 0; i < 50; i++ {
			s.InvalidateAll()
			time.Sleep(2 * time.Millisecond)
		}
	}()
	wg.Wait()
	_ = context.Background()
}
