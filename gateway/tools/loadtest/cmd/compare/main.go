// compare fires identical chat completion requests at TWO endpoints
// in parallel (our gateway vs. a baseline like OpenRouter) and prints
// a side-by-side p50/p95/p99 latency report. Lets you back up or
// refute the "faster than OpenRouter" claim with real numbers on the
// same prompts.
//
// Each request is dispatched to both endpoints from a fresh worker;
// the two calls run concurrently so the comparison is fair across
// network conditions. The same prompt body is sent to both, with the
// model alias swapped per side (since OpenRouter and our gateway use
// different naming conventions).
//
// Usage:
//
//	./compare \
//	  --a-target https://gateway.example.com/v1/chat/completions \
//	  --a-model  claude-sonnet-4-6 \
//	  --a-auth   "Bearer $FLUXRT_TOKEN" \
//	  --b-target https://openrouter.ai/api/v1/chat/completions \
//	  --b-model  anthropic/claude-sonnet-4 \
//	  --b-auth   "Bearer $OPENROUTER_KEY" \
//	  --rps 5 --duration 60s --prompts ./prompts.txt
//
// Output: separate p50/p95/p99/err-rate per side + a "delta" column
// showing how much faster (or slower) side A is.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var (
	flagATarget = flag.String("a-target", "", "side A (e.g. our gateway) chat URL")
	flagAModel  = flag.String("a-model", "", "side A model alias")
	flagAAuth   = flag.String("a-auth", "", "side A Authorization header value (e.g. 'Bearer xyz')")

	flagBTarget = flag.String("b-target", "", "side B (e.g. OpenRouter) chat URL")
	flagBModel  = flag.String("b-model", "", "side B model alias")
	flagBAuth   = flag.String("b-auth", "", "side B Authorization header value")

	flagRPS      = flag.Float64("rps", 5, "shared rate — applied to BOTH sides in parallel")
	flagDuration = flag.Duration("duration", 60*time.Second, "total run length")
	flagPrompts  = flag.String("prompts", "", "newline-separated prompts file; rotates through them; default = 5 built-in")
	flagMaxTok   = flag.Int("max-tokens", 64, "max_tokens per request")
)

var defaultPrompts = []string{
	"In one sentence, summarize what HTTP/2 multiplexing is.",
	"Translate to French: 'The quick brown fox jumps over the lazy dog.'",
	"What is the time complexity of a balanced binary search tree's lookup?",
	"Write a Python one-liner that reverses a string.",
	"Name three rivers in Europe and the cities they pass through.",
}

type sample struct {
	at      time.Time
	latency float64
	status  int
	side    byte // 'A' or 'B'
}

func main() {
	flag.Parse()
	if *flagATarget == "" || *flagBTarget == "" {
		fmt.Fprintln(os.Stderr, "both --a-target and --b-target are required")
		os.Exit(1)
	}

	prompts := defaultPrompts
	if *flagPrompts != "" {
		lines, err := readLines(*flagPrompts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read prompts: %v\n", err)
			os.Exit(1)
		}
		if len(lines) > 0 {
			prompts = lines
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), *flagDuration)
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() { <-sigCh; cancel() }()

	clientA := &http.Client{Timeout: 60 * time.Second}
	clientB := &http.Client{Timeout: 60 * time.Second}

	samples := make(chan sample, 4096)
	var promptIdx atomic.Int64
	rateInterval := time.Duration(float64(time.Second) / *flagRPS)

	var wg sync.WaitGroup
	pump := func() {
		defer wg.Done()
		t := time.NewTicker(rateInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				p := prompts[int(promptIdx.Add(1))%len(prompts)]

				// Fire both sides in parallel.
				var sg sync.WaitGroup
				sg.Add(2)
				go func() {
					defer sg.Done()
					s := issue(ctx, clientA, *flagATarget, *flagAModel, *flagAAuth, p)
					s.side = 'A'
					select {
					case samples <- s:
					default:
					}
				}()
				go func() {
					defer sg.Done()
					s := issue(ctx, clientB, *flagBTarget, *flagBModel, *flagBAuth, p)
					s.side = 'B'
					select {
					case samples <- s:
					default:
					}
				}()
				sg.Wait()
			}
		}
	}
	wg.Add(1)
	go pump()

	// Collector.
	var all []sample
	done := make(chan struct{})
	go func() {
		for s := range samples {
			all = append(all, s)
		}
		close(done)
	}()

	// Progress.
	pCtx, pCancel := context.WithCancel(ctx)
	defer pCancel()
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		start := time.Now()
		for {
			select {
			case <-pCtx.Done():
				return
			case <-t.C:
				fmt.Printf("[%.0fs] samples=%d\n", time.Since(start).Seconds(), len(all))
			}
		}
	}()

	<-ctx.Done()
	wg.Wait()
	close(samples)
	<-done

	report(all)
}

func issue(ctx context.Context, c *http.Client, target, model, auth, prompt string) sample {
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]any{{"role": "user", "content": prompt}},
		"max_tokens": *flagMaxTok,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(body))
	if err != nil {
		return sample{at: time.Now(), status: 0}
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	start := time.Now()
	resp, err := c.Do(req)
	elapsed := float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		return sample{at: time.Now(), latency: elapsed, status: 0}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return sample{at: time.Now(), latency: elapsed, status: resp.StatusCode}
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	var out []string
	for sc.Scan() {
		line := sc.Text()
		if line != "" {
			out = append(out, line)
		}
	}
	return out, sc.Err()
}

func report(all []sample) {
	if len(all) == 0 {
		fmt.Println("\nno samples")
		return
	}
	var a, b []sample
	for _, s := range all {
		if s.side == 'A' {
			a = append(a, s)
		} else {
			b = append(b, s)
		}
	}
	fmt.Println("\n========== SIDE-BY-SIDE REPORT ==========")
	fmt.Printf("%-20s %12s %12s %12s\n", "metric", "side A", "side B", "delta")
	fmt.Println("    target A:", *flagATarget, "model:", *flagAModel)
	fmt.Println("    target B:", *flagBTarget, "model:", *flagBModel)

	row("count", float64(len(a)), float64(len(b)))
	row("ok%", okPct(a), okPct(b))

	for _, p := range []float64{50, 90, 95, 99, 99.9} {
		row(fmt.Sprintf("p%s (ms)", trimZero(p)), percentile(a, p), percentile(b, p))
	}

	// Save raw JSON for plotting.
	outFile := fmt.Sprintf("compare-%d.json", time.Now().Unix())
	if f, err := os.Create(outFile); err == nil {
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		raw := map[string]any{
			"target_a": *flagATarget, "model_a": *flagAModel,
			"target_b": *flagBTarget, "model_b": *flagBModel,
			"samples_a": latArr(a),
			"samples_b": latArr(b),
		}
		_ = enc.Encode(raw)
		f.Close()
		fmt.Printf("\nraw saved: %s\n", outFile)
	}
}

func row(label string, ra, rb float64) {
	delta := rb - ra
	deltaStr := fmt.Sprintf("%+.1f", delta)
	if math.Abs(ra) > 0.01 {
		deltaStr = fmt.Sprintf("%+.1f (%+.0f%%)", delta, 100*(rb-ra)/ra)
	}
	fmt.Printf("%-20s %12.1f %12.1f %15s\n", label, ra, rb, deltaStr)
}

func okPct(s []sample) float64 {
	if len(s) == 0 {
		return 0
	}
	ok := 0
	for _, x := range s {
		if x.status >= 200 && x.status < 300 {
			ok++
		}
	}
	return 100 * float64(ok) / float64(len(s))
}

func percentile(s []sample, p float64) float64 {
	if len(s) == 0 {
		return 0
	}
	lat := make([]float64, 0, len(s))
	for _, x := range s {
		if x.status >= 200 && x.status < 300 {
			lat = append(lat, x.latency)
		}
	}
	if len(lat) == 0 {
		return 0
	}
	sort.Float64s(lat)
	idx := int(float64(len(lat)-1) * p / 100)
	return lat[idx]
}

func latArr(s []sample) []float64 {
	out := make([]float64, 0, len(s))
	for _, x := range s {
		out = append(out, x.latency)
	}
	return out
}

func trimZero(f float64) string {
	if f == math.Trunc(f) {
		return fmt.Sprintf("%.0f", f)
	}
	return fmt.Sprintf("%g", f)
}
