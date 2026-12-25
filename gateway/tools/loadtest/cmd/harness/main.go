// harness is the gateway load-test driver. It fires HTTP POSTs at the
// gateway's /v1/chat/completions endpoint at a configurable steady RPS
// for a configurable duration, records per-request latency in an
// HDR-style histogram, and prints a final report (throughput, p50,
// p95, p99, errors by class).
//
// Optional: --pprof <gateway-url> scrapes a 30 s CPU profile every
// --pprof-every minutes during the run so we can correlate hot spots
// with the load curve.
//
// Usage:
//
//	go run ./tools/loadtest/cmd/harness \
//	  --target http://127.0.0.1:8002/v1/chat/completions \
//	  --model mock-model \
//	  --rps 500 --duration 60s --concurrency 200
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
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/time/rate"
)

var (
	flagTarget      = flag.String("target", "http://127.0.0.1:8002/v1/chat/completions", "gateway chat endpoint")
	flagModel       = flag.String("model", "", "model alias to send (empty = list models from gateway)")
	flagRPS         = flag.Float64("rps", 100, "target steady requests per second")
	flagDuration    = flag.Duration("duration", 60*time.Second, "test duration")
	flagConcurrency = flag.Int("concurrency", 100, "concurrent client workers")
	flagAuth        = flag.String("auth", "", "Bearer token (omit if AUTH_DISABLED=1 on gateway)")
	flagRaceCount   = flag.Int("race", 0, "X-Runtime-Race-Count header (0 = off)")
	flagPProf       = flag.String("pprof", "", "gateway pprof base URL (e.g. http://127.0.0.1:8002); empty = no scraping")
	flagPProfEvery  = flag.Duration("pprof-every", 0, "scrape interval (e.g. 5m); 0 = off")
	flagOutDir      = flag.String("out", "./loadtest-results", "output directory for pprof + report")
	flagPrompt      = flag.String("prompt", "Say hello in one short sentence.", "user prompt to send")
	flagStream      = flag.Bool("stream", false, "ask for a streamed answer and measure its first byte")
	flagUniqueBody  = flag.Bool("unique-body", true, "append a unique nonce per request to bust the response cache (set false to bench cache hits)")
)

type result struct {
	latencyMs float64
	status    int
	errClass  string
}

// histogram is a simplified HDR-style histogram with logarithmically
// scaled buckets. Resolution is ~1 % across the relevant 1 ms..60 s
// range, fast enough for hot-path recording on 5K req/s.
type histogram struct {
	buckets [bucketCount]int64
}

const (
	bucketCount    = 4096
	bucketBaseMs   = 0.1      // smallest resolved latency
	bucketMaxMs    = 60000    // 60 s ceiling
	bucketLogRange = 13.84964 // log(bucketMaxMs / bucketBaseMs)
)

func bucketIndex(latencyMs float64) int {
	if latencyMs <= bucketBaseMs {
		return 0
	}
	if latencyMs >= bucketMaxMs {
		return bucketCount - 1
	}
	// idx = (log(v/base) / logRange) * bucketCount
	r := (logFast(latencyMs/bucketBaseMs) / bucketLogRange) * float64(bucketCount)
	idx := int(r)
	if idx >= bucketCount {
		idx = bucketCount - 1
	}
	return idx
}

// logFast: math.Log natural — keeping it unaliased here so we can swap
// for a SIMD log later if it shows up in profiles.
func logFast(x float64) float64 {
	// math.Log is intrinsified in modern Go (asm impl), no need to
	// hand-roll. Importing math at file scope.
	return mathLog(x)
}

func (h *histogram) record(latencyMs float64) {
	idx := bucketIndex(latencyMs)
	atomic.AddInt64(&h.buckets[idx], 1)
}

func (h *histogram) percentile(p float64) float64 {
	var total int64
	for i := range h.buckets {
		total += atomic.LoadInt64(&h.buckets[i])
	}
	if total == 0 {
		return 0
	}
	target := int64(float64(total) * p / 100)
	var seen int64
	for i := range h.buckets {
		seen += atomic.LoadInt64(&h.buckets[i])
		if seen >= target {
			return bucketBaseMs * mathExp(float64(i)/float64(bucketCount)*bucketLogRange)
		}
	}
	return bucketBaseMs * mathExp(bucketLogRange)
}

func (h *histogram) count() int64 {
	var total int64
	for i := range h.buckets {
		total += atomic.LoadInt64(&h.buckets[i])
	}
	return total
}

func main() {
	flag.Parse()
	boostSchedulerResolution()

	if err := os.MkdirAll(*flagOutDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir out: %v\n", err)
		os.Exit(1)
	}

	model := *flagModel
	if model == "" {
		fmt.Fprintln(os.Stderr, "no --model provided; use --model <alias>")
		os.Exit(1)
	}

	// When --unique-body is on, we don't pre-build the body — each
	// worker builds its own with a fresh nonce to bust the gateway's
	// response cache and force the full dispatch hot path on every
	// request.
	var staticBody []byte
	if !*flagUniqueBody {
		staticBody = buildRequestBody(model, *flagPrompt, 0)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *flagDuration)
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println("\nshutdown signal received, draining...")
		cancel()
	}()

	hist := &histogram{}
	var (
		totalSent atomic.Int64
		totalOK   atomic.Int64
		totalErr  atomic.Int64
		errByCls  sync.Map // status code -> *atomic.Int64
	)

	// pprof scraper.
	if *flagPProf != "" && *flagPProfEvery > 0 {
		go scrapePProfLoop(ctx, *flagPProf, *flagOutDir, *flagPProfEvery)
	}

	// Token-bucket scheduler: golang.org/x/time/rate.Limiter handles
	// fractional intervals natively and is NOT bound by the OS timer
	// resolution (Windows defaults to ~15.6 ms which capped the old
	// time.Ticker driver around 1.7 K rps). Burst is sized to absorb
	// short scheduling stalls without overshooting the target on the
	// long-run average.
	burst := int(*flagRPS / 10)
	if burst < 16 {
		burst = 16
	}
	limiter := rate.NewLimiter(rate.Limit(*flagRPS), burst)
	fireCh := make(chan struct{}, *flagConcurrency)

	transport := &http.Transport{
		MaxIdleConns:        *flagConcurrency * 2,
		MaxIdleConnsPerHost: *flagConcurrency * 2,
		IdleConnTimeout:     90 * time.Second,
	}
	client := &http.Client{Transport: transport, Timeout: 60 * time.Second}

	var workerWG sync.WaitGroup
	var nonce atomic.Int64
	for i := 0; i < *flagConcurrency; i++ {
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			for range fireCh {
				reqBody := staticBody
				if *flagUniqueBody {
					reqBody = buildRequestBody(model, *flagPrompt, nonce.Add(1))
				}
				start := time.Now()
				var first time.Time
				status, errCls := issue(ctx, client, reqBody, &first)
				if first.IsZero() {
					first = time.Now()
				}
				elapsed := float64(first.Sub(start).Microseconds()) / 1000.0
				hist.record(elapsed)
				totalSent.Add(1)
				if errCls == "" && status >= 200 && status < 300 {
					totalOK.Add(1)
				} else {
					totalErr.Add(1)
				}
				key := fmt.Sprintf("%d", status)
				if errCls != "" {
					key = errCls
				}
				v, _ := errByCls.LoadOrStore(key, new(atomic.Int64))
				v.(*atomic.Int64).Add(1)
			}
		}()
	}

	// Progress printer.
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		startWall := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				sent := totalSent.Load()
				okN := totalOK.Load()
				errN := totalErr.Load()
				elapsed := time.Since(startWall).Seconds()
				p50 := hist.percentile(50)
				p95 := hist.percentile(95)
				rps := float64(sent) / elapsed
				fmt.Printf("[%.0fs] sent=%d ok=%d err=%d rps=%.0f p50=%.1fms p95=%.1fms\n",
					elapsed, sent, okN, errN, rps, p50, p95)
			}
		}
	}()

	// Driver: limiter.Wait blocks until the next token is available.
	// On a multi-core box this calls runtime.Gosched() internally
	// rather than relying on the OS timer, so it tracks the target
	// rate even at 50k+ rps where time.Ticker fails completely.
	go func() {
		defer close(fireCh)
		for {
			if err := limiter.Wait(ctx); err != nil {
				return
			}
			select {
			case fireCh <- struct{}{}:
			default:
				// channel saturated = workers can't keep up
				// (the open-loop deficit shows up in the final RPS).
			}
		}
	}()

	<-ctx.Done()
	workerWG.Wait()

	fmt.Println("\n========== REPORT ==========")
	sent := totalSent.Load()
	okN := totalOK.Load()
	errN := totalErr.Load()
	fmt.Printf("Duration:       %s\n", flagDuration.String())
	fmt.Printf("Sent:           %d\n", sent)
	fmt.Printf("OK:             %d (%.1f%%)\n", okN, pct(okN, sent))
	fmt.Printf("Errors:         %d (%.1f%%)\n", errN, pct(errN, sent))
	fmt.Printf("Throughput:     %.1f req/s\n", float64(sent)/flagDuration.Seconds())
	fmt.Printf("p50 latency:    %.1f ms\n", hist.percentile(50))
	fmt.Printf("p90 latency:    %.1f ms\n", hist.percentile(90))
	fmt.Printf("p95 latency:    %.1f ms\n", hist.percentile(95))
	fmt.Printf("p99 latency:    %.1f ms\n", hist.percentile(99))
	fmt.Printf("p99.9 latency:  %.1f ms\n", hist.percentile(99.9))
	fmt.Println()
	fmt.Println("Status / error breakdown:")
	type cls struct {
		k string
		n int64
	}
	var classes []cls
	errByCls.Range(func(k, v any) bool {
		classes = append(classes, cls{k.(string), v.(*atomic.Int64).Load()})
		return true
	})
	sort.Slice(classes, func(i, j int) bool { return classes[i].n > classes[j].n })
	for _, c := range classes {
		fmt.Printf("  %-20s %d (%.1f%%)\n", c.k, c.n, pct(c.n, sent))
	}

	// Persist JSON report next to pprof captures.
	report := map[string]any{
		"duration_s":  flagDuration.Seconds(),
		"sent":        sent,
		"ok":          okN,
		"errors":      errN,
		"throughput":  float64(sent) / flagDuration.Seconds(),
		"p50_ms":      hist.percentile(50),
		"p90_ms":      hist.percentile(90),
		"p95_ms":      hist.percentile(95),
		"p99_ms":      hist.percentile(99),
		"p99_9_ms":    hist.percentile(99.9),
		"breakdown":   classBreakdown(&errByCls),
		"target":      *flagTarget,
		"model":       *flagModel,
		"target_rps":  *flagRPS,
		"concurrency": *flagConcurrency,
		"race":        *flagRaceCount,
	}
	reportPath := filepath.Join(*flagOutDir, fmt.Sprintf("report-%d.json", time.Now().Unix()))
	if f, err := os.Create(reportPath); err == nil {
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
		_ = f.Close()
		fmt.Printf("\nReport saved to %s\n", reportPath)
	}
}

func buildRequestBody(model, prompt string, nonce int64) []byte {
	content := prompt
	if nonce > 0 {
		content = fmt.Sprintf("%s [req-%d]", prompt, nonce)
	}
	payload := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{"role": "user", "content": content},
		},
		"max_tokens": 64,
		"stream":     *flagStream,
	}
	b, _ := json.Marshal(payload)
	return b
}

func issue(ctx context.Context, c *http.Client, body []byte, first *time.Time) (int, string) {
	req, err := http.NewRequestWithContext(ctx, "POST", *flagTarget, bytes.NewReader(body))
	if err != nil {
		return 0, "build_error"
	}
	req.Header.Set("Content-Type", "application/json")
	if *flagAuth != "" {
		req.Header.Set("Authorization", "Bearer "+*flagAuth)
	}
	if *flagRaceCount > 0 {
		req.Header.Set("X-Runtime-Race-Count", fmt.Sprintf("%d", *flagRaceCount))
	}
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, "ctx_cancel"
		}
		return 0, "transport_error"
	}
	defer resp.Body.Close()
	var one [1]byte
	_, _ = io.ReadFull(resp.Body, one[:])
	*first = time.Now()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, ""
}

func scrapePProfLoop(ctx context.Context, base, outDir string, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			scrapePProf(base, outDir)
		}
	}
}

func scrapePProf(base, outDir string) {
	resp, err := http.Get(base + "/debug/pprof/profile?seconds=30")
	if err != nil {
		fmt.Fprintf(os.Stderr, "pprof scrape failed: %v\n", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		fmt.Fprintf(os.Stderr, "pprof scrape status %d\n", resp.StatusCode)
		return
	}
	path := filepath.Join(outDir, fmt.Sprintf("cpu-%d.pprof", time.Now().Unix()))
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = io.Copy(f, resp.Body)
	fmt.Printf("pprof captured -> %s\n", path)
}

func pct(n, d int64) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) * 100 / float64(d)
}

func classBreakdown(m *sync.Map) map[string]int64 {
	out := map[string]int64{}
	m.Range(func(k, v any) bool {
		out[k.(string)] = v.(*atomic.Int64).Load()
		return true
	})
	return out
}
