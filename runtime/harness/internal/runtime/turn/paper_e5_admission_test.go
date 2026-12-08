package turn

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"
)

type e5Acquirer func(ctx context.Context, user string) (func(), error)

func e5Nested(global, perApp, perUser int) e5Acquirer {
	p := NewPool(PoolConfig{GlobalCap: global, PerAppCap: perApp, PerUserCap: perUser})
	return func(ctx context.Context, user string) (func(), error) {
		tok, err := p.Acquire(ctx, "app", user)
		if err != nil {
			return nil, err
		}
		return tok.Release, nil
	}
}

func e5Reversed(global, perApp, perUser int) e5Acquirer {
	g := make(chan struct{}, global)
	a := make(chan struct{}, perApp)
	var mu sync.Mutex
	users := map[string]chan struct{}{}
	return func(ctx context.Context, user string) (func(), error) {
		mu.Lock()
		u, ok := users[user]
		if !ok {
			u = make(chan struct{}, perUser)
			users[user] = u
		}
		mu.Unlock()
		if err := acquire(ctx, g); err != nil {
			return nil, err
		}
		if err := acquire(ctx, a); err != nil {
			<-g
			return nil, err
		}
		if err := acquire(ctx, u); err != nil {
			<-a
			<-g
			return nil, err
		}
		return func() { <-u; <-a; <-g }, nil
	}
}

func e5GlobalOnly(global int) e5Acquirer {
	p := NewPool(PoolConfig{GlobalCap: global})
	return func(ctx context.Context, user string) (func(), error) {
		tok, err := p.Acquire(ctx, "app", user)
		if err != nil {
			return nil, err
		}
		return tok.Release, nil
	}
}

func e5Run(acq e5Acquirer, heavy, lightUsers int, period, span, work time.Duration) (light []float64, heavyDone time.Duration) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	start := time.Now()
	turn := func(user string, isLight bool) {
		defer wg.Done()
		t0 := time.Now()
		release, err := acq(context.Background(), user)
		if err != nil {
			return
		}
		wait := time.Since(t0)
		time.Sleep(work)
		release()
		mu.Lock()
		if isLight {
			light = append(light, float64(wait.Microseconds())/1000)
		} else if d := time.Since(start); d > heavyDone {
			heavyDone = d
		}
		mu.Unlock()
	}
	for i := 0; i < heavy; i++ {
		wg.Add(1)
		go turn("heavy", false)
	}
	tick := time.NewTicker(period)
	for time.Since(start) < span {
		<-tick.C
		for u := 0; u < lightUsers; u++ {
			wg.Add(1)
			go turn(fmt.Sprintf("light-%d", u), true)
		}
	}
	tick.Stop()
	wg.Wait()
	return light, heavyDone
}

func TestPaperE5_Admission(t *testing.T) {
	path := os.Getenv("FLUXRT_PAPER_E5")
	if path == "" {
		t.Skip("set FLUXRT_PAPER_E5=<csv path> to run the paper's admission experiment")
	}
	const global, perApp, perUser, heavy, lightUsers = 16, 12, 4, 400, 10
	period, span, work := 100*time.Millisecond, 2*time.Second, 50*time.Millisecond
	reps := 5
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintln(f, "run,policy,light_turns,p50_ms,p95_ms,p99_ms,max_ms,min_ms,heavy_done_ms")
	for run := 1; run <= reps; run++ {
		for _, c := range []struct {
			name string
			acq  e5Acquirer
		}{
			{"nested", e5Nested(global, perApp, perUser)},
			{"reversed", e5Reversed(global, perApp, perUser)},
			{"global-only", e5GlobalOnly(global)},
		} {
			light, done := e5Run(c.acq, heavy, lightUsers, period, span, work)
			sort.Float64s(light)
			q := func(p float64) float64 { return light[min(len(light)-1, int(p*float64(len(light))))] }
			fmt.Fprintf(f, "%d,%s,%d,%.2f,%.2f,%.2f,%.2f,%.2f,%d\n", run, c.name, len(light), q(.5), q(.95), q(.99), light[len(light)-1], light[0], done.Milliseconds())
			t.Logf("run %d %s light p50=%.1f p99=%.1f min=%.1f heavy_done=%v", run, c.name, q(.5), q(.99), light[0], done)
		}
	}
}
