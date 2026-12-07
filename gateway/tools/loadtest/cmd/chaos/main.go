// chaos drives a steady load against the gateway, then on a schedule
// flips the mock upstream to return errors (simulating a provider
// outage) and back to healthy. The harness measures MTTR — how long
// the gateway takes to route around the failing provider via its
// failover + health store.
//
// What it tests:
//
//	t=0      → steady 200 OK at p50 ≈ upstream_latency
//	t=T1     → mock flipped to 100% 500 errors (provider "down")
//	t=T1+x   → gateway marks the credential blocked after 3 consec
//	           failures; subsequent requests fall back to next route
//	t=T1+y   → end-to-end success rate climbs back to ~100 % at the
//	           cost of failover latency
//	t=T2     → mock flipped back to healthy
//	t=T2+z   → route prober (60 s) un-blocks the credential
//
// We compute:
//   - failure_window_s: time between mock flip and first sustained 200
//   - lost_requests:    count of failed requests during the window
//   - mttr_ms:          median time from outage start to recovered 200
//
// Requires the mock upstream to expose a `POST /admin/chaos` endpoint
// that toggles its error rate at runtime (see cmd/mockupstream).
//
// Usage:
//
//	./chaos --gateway http://127.0.0.1:8002 \
//	        --mock http://127.0.0.1:9001 \
//	        --model loadtest-mock \
//	        --rps 200 --chaos-at 30s --chaos-duration 30s
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var (
	flagGateway       = flag.String("gateway", "http://127.0.0.1:8002", "gateway base")
	flagMock          = flag.String("mock", "http://127.0.0.1:9001", "mock upstream control endpoint")
	flagModel         = flag.String("model", "loadtest-mock", "alias to dispatch")
	flagRPS           = flag.Int("rps", 200, "target rps during the run")
	flagWarmup        = flag.Duration("warmup", 10*time.Second, "healthy steady-state before flipping the mock")
	flagChaosAt       = flag.Duration("chaos-at", 30*time.Second, "delay from start to chaos onset")
	flagChaosDuration = flag.Duration("chaos-duration", 30*time.Second, "how long the mock stays broken")
	flagAuth          = flag.String("auth", "", "Bearer token (empty = no auth header)")
	flagTotal         = flag.Duration("total", 2*time.Minute, "total run duration")
)

type tick struct {
	at     time.Time
	status int
	err    string
}

func main() {
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *flagTotal)
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() { <-sigCh; cancel() }()

	client := &http.Client{Timeout: 15 * time.Second}
	mockClient := &http.Client{Timeout: 5 * time.Second}

	// Bodies must be unique per request — the gateway's response
	// cache (5 min TTL) would otherwise serve every probe from RAM
	// after the first hit and mask any upstream failure.
	var bodyNonce atomic.Int64
	buildBody := func() []byte {
		n := bodyNonce.Add(1)
		b, _ := json.Marshal(map[string]any{
			"model": *flagModel,
			"messages": []map[string]any{
				{"role": "user", "content": fmt.Sprintf("chaos probe %d", n)},
			},
			"max_tokens": 16,
		})
		return b
	}

	ticks := make(chan tick, 4096)
	var sent atomic.Int64
	var ok, errs atomic.Int64

	// Single driver ticker + bounded worker pool. The earlier version
	// gave every worker its own ticker, which spawned ~200 timer
	// goroutines and hit Windows' 10K-thread ceiling under load.
	rateInterval := time.Second / time.Duration(*flagRPS)
	fireCh := make(chan struct{}, 100)
	const workers = 50

	wg := sync.WaitGroup{}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range fireCh {
				sent.Add(1)
				at := time.Now()
				req, _ := http.NewRequestWithContext(ctx, "POST",
					*flagGateway+"/v1/chat/completions", bytes.NewReader(buildBody()))
				req.Header.Set("Content-Type", "application/json")
				if *flagAuth != "" {
					req.Header.Set("Authorization", "Bearer "+*flagAuth)
				}
				resp, err := client.Do(req)
				if err != nil {
					errs.Add(1)
					select {
					case ticks <- tick{at: at, status: 0, err: err.Error()}:
					default:
					}
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					ok.Add(1)
				} else {
					errs.Add(1)
				}
				select {
				case ticks <- tick{at: at, status: resp.StatusCode}:
				default:
				}
			}
		}()
	}

	// Driver: one ticker emits fires at the target RPS.
	go func() {
		t := time.NewTicker(rateInterval)
		defer t.Stop()
		defer close(fireCh)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				select {
				case fireCh <- struct{}{}:
				default:
				}
			}
		}
	}()

	// Chaos orchestrator.
	chaosOn := make(chan time.Time, 1)
	chaosOff := make(chan time.Time, 1)
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(*flagChaosAt):
			toggleMock(mockClient, *flagMock, 1.0)
			now := time.Now()
			fmt.Printf("[%.0fs] CHAOS ON  — mock flipped to 100%% errors\n", time.Since(at0()).Seconds())
			chaosOn <- now
			select {
			case <-ctx.Done():
				return
			case <-time.After(*flagChaosDuration):
				toggleMock(mockClient, *flagMock, 0)
				now := time.Now()
				fmt.Printf("[%.0fs] CHAOS OFF — mock back to healthy\n", time.Since(at0()).Seconds())
				chaosOff <- now
			}
		}
	}()

	// Progress.
	pCtx, pCancel := context.WithCancel(ctx)
	defer pCancel()
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-pCtx.Done():
				return
			case <-t.C:
				s := sent.Load()
				o := ok.Load()
				e := errs.Load()
				fmt.Printf("[%.0fs] sent=%d ok=%d err=%d ok_rate=%.1f%%\n",
					time.Since(at0()).Seconds(), s, o, e,
					100*float64(o)/float64(s+1))
			}
		}
	}()

	// Collector.
	var allTicks []tick
	collectorDone := make(chan struct{})
	go func() {
		for t := range ticks {
			allTicks = append(allTicks, t)
		}
		close(collectorDone)
	}()

	<-ctx.Done()
	wg.Wait()
	close(ticks)
	<-collectorDone

	// Final report.
	var chaosStart, chaosEnd time.Time
	select {
	case chaosStart = <-chaosOn:
	default:
	}
	select {
	case chaosEnd = <-chaosOff:
	default:
	}
	if chaosEnd.IsZero() {
		chaosEnd = time.Now()
	}

	report(allTicks, chaosStart, chaosEnd)
}

func toggleMock(c *http.Client, base string, rate float64) {
	body, _ := json.Marshal(map[string]any{"error_rate": rate})
	req, _ := http.NewRequest("POST", base+"/admin/chaos", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "chaos toggle failed: %v\n", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		fmt.Fprintf(os.Stderr, "chaos toggle status %d\n", resp.StatusCode)
	}
}

var startWall = time.Now()

func at0() time.Time { return startWall }

func report(ticks []tick, chaosStart, chaosEnd time.Time) {
	if len(ticks) == 0 {
		fmt.Println("\nno samples")
		return
	}
	var total, okN int
	for _, t := range ticks {
		total++
		if t.status >= 200 && t.status < 300 {
			okN++
		}
	}
	fmt.Println("\n========== CHAOS REPORT ==========")
	fmt.Printf("Total samples:        %d\n", total)
	fmt.Printf("OK overall:           %d (%.1f%%)\n", okN, 100*float64(okN)/float64(total))

	if chaosStart.IsZero() {
		fmt.Println("(no chaos window observed — run was too short)")
		return
	}

	// MTTR = time between chaos start and first sustained recovery
	// (5 consecutive 2xx after the first error).
	consec := 0
	const recoverWindow = 5
	var mttrStart, mttrEnd time.Time
	firstErrInWindow := false
	for _, t := range ticks {
		if t.at.Before(chaosStart) {
			continue
		}
		if !firstErrInWindow {
			if t.status >= 500 || t.status == 0 {
				firstErrInWindow = true
				mttrStart = t.at
			}
			continue
		}
		if t.status >= 200 && t.status < 300 {
			consec++
			if consec >= recoverWindow {
				mttrEnd = t.at
				break
			}
		} else {
			consec = 0
		}
	}

	if !mttrStart.IsZero() && !mttrEnd.IsZero() {
		mttr := mttrEnd.Sub(mttrStart)
		fmt.Printf("First error at:       %.1fs after chaos start\n",
			mttrStart.Sub(chaosStart).Seconds())
		fmt.Printf("Recovered at:         %.1fs after chaos start\n",
			mttrEnd.Sub(chaosStart).Seconds())
		fmt.Printf("MTTR (5 consec OK):   %.1fs\n", mttr.Seconds())
	} else {
		fmt.Println("MTTR:                 N/A (didn't observe a clean recovery window)")
	}

	// Lost requests in the chaos window.
	var lost int
	for _, t := range ticks {
		if t.at.Before(chaosStart) || t.at.After(chaosEnd) {
			continue
		}
		if t.status < 200 || t.status >= 300 {
			lost++
		}
	}
	fmt.Printf("Lost during outage:   %d requests\n", lost)
}
