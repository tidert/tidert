// soakmonitor runs alongside the harness during a long-duration test
// and scrapes the gateway's pprof endpoints + /debug/vars at a regular
// interval. Every sample is appended to a CSV; at exit it runs a
// simple linear-regression check on heap and goroutine count to flag
// suspect growth.
//
// Why a separate process: keeps the load harness focused on rate
// control. The monitor's pprof scrapes briefly pause the gateway (CPU
// profiles freeze goroutines, heap profiles take a STW snapshot), so
// having it as a side-car makes the timing explicit rather than
// hidden inside the harness driver.
//
// Usage (alongside harness):
//
//	./soakmonitor \
//	    --gateway http://127.0.0.1:8002 \
//	    --interval 60s \
//	    --duration 24h \
//	    --out ./loadtest-results/soak-$(date +%s)
package main

import (
	"context"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	flagGateway   = flag.String("gateway", "http://127.0.0.1:8002", "gateway base URL (must expose /debug/pprof)")
	flagInterval  = flag.Duration("interval", 60*time.Second, "scrape interval")
	flagDuration  = flag.Duration("duration", 24*time.Hour, "monitor duration; ctrl-c also stops cleanly")
	flagOutDir    = flag.String("out", "./loadtest-results/soak", "output directory")
	flagSavePprof = flag.Bool("save-pprof", false, "save raw pprof files (large; ~100 MB/24h)")
)

type sample struct {
	at              time.Time
	heapInUseBytes  int64
	heapAllocBytes  int64
	stackInUseBytes int64
	mSpanInUse      int64
	goroutines      int
	threads         int
	gcPauseTotalNs  int64
	gcCount         uint32
}

func main() {
	flag.Parse()
	if err := os.MkdirAll(*flagOutDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir out: %v\n", err)
		os.Exit(1)
	}

	csvPath := filepath.Join(*flagOutDir, "metrics.csv")
	f, err := os.Create(csvPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create csv: %v\n", err)
		os.Exit(1)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()

	_ = w.Write([]string{
		"timestamp", "elapsed_s",
		"heap_inuse_mb", "heap_alloc_mb",
		"stack_inuse_mb", "mspan_inuse_mb",
		"goroutines", "threads",
		"gc_pause_total_ms", "gc_count",
	})

	ctx, cancel := context.WithTimeout(context.Background(), *flagDuration)
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println("\nmonitor: stop signal received, draining...")
		cancel()
	}()

	client := &http.Client{Timeout: 20 * time.Second}
	start := time.Now()
	var samples []sample
	var mu sync.Mutex

	// First sample immediately, then every --interval.
	first := scrape(ctx, client)
	if first != nil {
		mu.Lock()
		samples = append(samples, *first)
		mu.Unlock()
		appendCSV(w, start, *first)
		w.Flush()
		fmt.Println(formatSample(start, *first))
	}

	ticker := time.NewTicker(*flagInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			finalReport(samples, start, *flagOutDir)
			return
		case <-ticker.C:
			s := scrape(ctx, client)
			if s == nil {
				continue
			}
			mu.Lock()
			samples = append(samples, *s)
			mu.Unlock()
			appendCSV(w, start, *s)
			w.Flush()
			fmt.Println(formatSample(start, *s))

			if *flagSavePprof {
				saveRawPprof(client, *flagOutDir, s.at)
			}
		}
	}
}

func scrape(ctx context.Context, client *http.Client) *sample {
	// We pull from /debug/pprof/heap (legacy text-debug=1 format) AND
	// /debug/pprof/goroutine?debug=1 — both expose plaintext counters
	// that are cheap and don't require parsing protobuf.
	s := &sample{at: time.Now()}

	if heap, err := fetchText(ctx, client, *flagGateway+"/debug/pprof/heap?debug=1"); err == nil {
		parseHeap(heap, s)
	}
	if gor, err := fetchText(ctx, client, *flagGateway+"/debug/pprof/goroutine?debug=1"); err == nil {
		s.goroutines = countGoroutines(gor)
	}
	// Threads is in the runtime/cmdline pprof entry — skip if not exposed.
	if th, err := fetchText(ctx, client, *flagGateway+"/debug/pprof/threadcreate?debug=1"); err == nil {
		s.threads = parseThreadcreateTop(th)
	}
	return s
}

func fetchText(ctx context.Context, client *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

// parseHeap extracts the runtime.MemStats summary block that
// pprof.WriteHeapProfile appends to the debug=1 text output. Looks
// like:
//
//	# runtime.MemStats
//	# Alloc = 1234567
//	# HeapInuse = 3456789
//	...
func parseHeap(body string, s *sample) {
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "# ") {
			continue
		}
		rest := strings.TrimPrefix(line, "# ")
		eq := strings.Index(rest, " = ")
		if eq < 0 {
			continue
		}
		key := rest[:eq]
		val := strings.TrimSpace(rest[eq+3:])
		switch key {
		case "HeapInuse":
			s.heapInUseBytes = parseInt(val)
		case "HeapAlloc":
			s.heapAllocBytes = parseInt(val)
		case "StackInuse":
			s.stackInUseBytes = parseInt(val)
		case "MSpanInuse":
			s.mSpanInUse = parseInt(val)
		case "PauseTotalNs":
			s.gcPauseTotalNs = parseInt(val)
		case "NumGC":
			s.gcCount = uint32(parseInt(val))
		}
	}
}

func parseInt(s string) int64 {
	n, _ := strconv.ParseInt(strings.Fields(s)[0], 10, 64)
	return n
}

func countGoroutines(body string) int {
	// First line is "goroutine profile: total <N>"
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "goroutine profile: total ") {
			n, _ := strconv.Atoi(strings.TrimPrefix(line, "goroutine profile: total "))
			return n
		}
	}
	return 0
}

func parseThreadcreateTop(body string) int {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "threadcreate profile: total ") {
			n, _ := strconv.Atoi(strings.TrimPrefix(line, "threadcreate profile: total "))
			return n
		}
	}
	return 0
}

func formatSample(start time.Time, s sample) string {
	return fmt.Sprintf(
		"[%6.0fs] heap_inuse=%6.1fMB stack=%5.1fMB goroutines=%4d threads=%3d gc=%d (%.1fs total pause)",
		time.Since(start).Seconds(),
		float64(s.heapInUseBytes)/1024/1024,
		float64(s.stackInUseBytes)/1024/1024,
		s.goroutines,
		s.threads,
		s.gcCount,
		float64(s.gcPauseTotalNs)/1e9,
	)
}

func appendCSV(w *csv.Writer, start time.Time, s sample) {
	_ = w.Write([]string{
		s.at.UTC().Format(time.RFC3339Nano),
		fmt.Sprintf("%.1f", s.at.Sub(start).Seconds()),
		fmt.Sprintf("%.2f", float64(s.heapInUseBytes)/1024/1024),
		fmt.Sprintf("%.2f", float64(s.heapAllocBytes)/1024/1024),
		fmt.Sprintf("%.2f", float64(s.stackInUseBytes)/1024/1024),
		fmt.Sprintf("%.2f", float64(s.mSpanInUse)/1024/1024),
		strconv.Itoa(s.goroutines),
		strconv.Itoa(s.threads),
		fmt.Sprintf("%.1f", float64(s.gcPauseTotalNs)/1e6),
		strconv.Itoa(int(s.gcCount)),
	})
}

func saveRawPprof(client *http.Client, dir string, at time.Time) {
	for _, kind := range []string{"heap", "goroutine"} {
		resp, err := client.Get(fmt.Sprintf("%s/debug/pprof/%s", *flagGateway, kind))
		if err != nil {
			continue
		}
		path := filepath.Join(dir, fmt.Sprintf("%s-%d.pprof", kind, at.Unix()))
		f, err := os.Create(path)
		if err != nil {
			resp.Body.Close()
			continue
		}
		_, _ = io.Copy(f, resp.Body)
		resp.Body.Close()
		f.Close()
	}
	_ = pprof.Lookup // keep import used in non-vendor builds
}

// finalReport runs a linear-regression check on heap + goroutine
// growth. A leak shows up as a non-zero slope > a threshold; a stable
// gateway has slope ≈ 0 (heap oscillates around the steady-state
// working set, but the long-run trend is flat).
func finalReport(samples []sample, start time.Time, outDir string) {
	if len(samples) < 5 {
		fmt.Println("\nfewer than 5 samples — skipping growth analysis")
		return
	}
	xs := make([]float64, len(samples))
	heap := make([]float64, len(samples))
	gr := make([]float64, len(samples))
	stk := make([]float64, len(samples))
	for i, s := range samples {
		xs[i] = s.at.Sub(start).Seconds()
		heap[i] = float64(s.heapInUseBytes) / 1024 / 1024
		gr[i] = float64(s.goroutines)
		stk[i] = float64(s.stackInUseBytes) / 1024 / 1024
	}
	heapSlope, heapR2 := linReg(xs, heap)
	grSlope, grR2 := linReg(xs, gr)
	stkSlope, stkR2 := linReg(xs, stk)

	fmt.Println("\n========== SOAK REPORT ==========")
	fmt.Printf("Duration:           %.1f min (%d samples)\n",
		(samples[len(samples)-1].at.Sub(samples[0].at)).Minutes(),
		len(samples))
	fmt.Printf("Heap inuse:         %.1f MB -> %.1f MB (Δ %+.1f MB)\n",
		heap[0], heap[len(heap)-1], heap[len(heap)-1]-heap[0])
	fmt.Printf("Heap slope:         %+.3f MB/min (R²=%.2f)\n", heapSlope*60, heapR2)
	fmt.Printf("Goroutines:         %.0f -> %.0f (Δ %+.0f)\n",
		gr[0], gr[len(gr)-1], gr[len(gr)-1]-gr[0])
	fmt.Printf("Goroutine slope:    %+.2f /min (R²=%.2f)\n", grSlope*60, grR2)
	fmt.Printf("Stack inuse slope:  %+.3f MB/min (R²=%.2f)\n", stkSlope*60, stkR2)

	fmt.Println()
	verdict := []string{}
	// Threshold: a real leak grows at least 1 MB/min linearly with
	// high correlation. Below that we can't distinguish leak from
	// noise on a 15-min sample.
	if math.Abs(heapSlope*60) > 1 && heapR2 > 0.6 {
		verdict = append(verdict, fmt.Sprintf("⚠ heap appears to grow at %+.2f MB/min (R²=%.2f) — possible leak", heapSlope*60, heapR2))
	} else {
		verdict = append(verdict, "✓ heap is stable")
	}
	if math.Abs(grSlope*60) > 5 && grR2 > 0.6 {
		verdict = append(verdict, fmt.Sprintf("⚠ goroutines grow at %+.1f /min (R²=%.2f) — possible leak", grSlope*60, grR2))
	} else {
		verdict = append(verdict, "✓ goroutine count is stable")
	}
	if math.Abs(stkSlope*60) > 0.5 && stkR2 > 0.6 {
		verdict = append(verdict, fmt.Sprintf("⚠ stack grows at %+.2f MB/min — goroutines holding more state", stkSlope*60))
	} else {
		verdict = append(verdict, "✓ stack inuse is stable")
	}
	for _, v := range verdict {
		fmt.Println(" ", v)
	}

	// Persist JSON summary alongside the CSV.
	summary := map[string]any{
		"duration_min":            (samples[len(samples)-1].at.Sub(samples[0].at)).Minutes(),
		"samples":                 len(samples),
		"heap_start_mb":           heap[0],
		"heap_end_mb":             heap[len(heap)-1],
		"heap_slope_mb_per_min":   heapSlope * 60,
		"heap_r2":                 heapR2,
		"goroutines_start":        gr[0],
		"goroutines_end":          gr[len(gr)-1],
		"goroutine_slope_per_min": grSlope * 60,
		"goroutine_r2":            grR2,
		"stack_slope_mb_per_min":  stkSlope * 60,
		"stack_r2":                stkR2,
	}
	if f, err := os.Create(filepath.Join(outDir, "summary.json")); err == nil {
		fmt.Fprintf(f, "{\n")
		first := true
		for k, v := range summary {
			if !first {
				fmt.Fprintf(f, ",\n")
			}
			first = false
			fmt.Fprintf(f, "  %q: %v", k, v)
		}
		fmt.Fprintf(f, "\n}\n")
		f.Close()
	}
}

// linReg returns slope (units of y per unit of x) and the coefficient
// of determination R² (0..1). A leak shows up as a positive slope
// with R² > 0.5 — a high R² means the growth is consistent over time,
// not noise.
func linReg(xs, ys []float64) (float64, float64) {
	n := float64(len(xs))
	if n < 2 {
		return 0, 0
	}
	var sx, sy, sxy, sx2, sy2 float64
	for i := range xs {
		sx += xs[i]
		sy += ys[i]
		sxy += xs[i] * ys[i]
		sx2 += xs[i] * xs[i]
		sy2 += ys[i] * ys[i]
	}
	denom := n*sx2 - sx*sx
	if denom == 0 {
		return 0, 0
	}
	slope := (n*sxy - sx*sy) / denom
	// R² = 1 - SSres/SStot
	meanY := sy / n
	var ssRes, ssTot float64
	for i := range xs {
		pred := (sy-slope*sx)/n + slope*xs[i]
		ssRes += (ys[i] - pred) * (ys[i] - pred)
		ssTot += (ys[i] - meanY) * (ys[i] - meanY)
	}
	if ssTot == 0 {
		return slope, 0
	}
	return slope, 1 - ssRes/ssTot
}
