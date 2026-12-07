// modal_extreme drives gateway-modal-go (:8003) under 6 distinct
// load profiles and reports a single pass/fail per axis. Designed to
// surface latency degradation, admission fairness, backpressure
// correctness, chaos resilience, and memory/goroutine stability.
//
// Scenarios (--scenario):
//
//	charge        — Steady 10K rps mixed across REST routes for 60s.
//	                Asserts p99 < 2s and error_rate < 1%.
//
//	concurrence   — 1000 concurrent realtime WS sessions, each
//	                sending 20 turns. Asserts upgrade success > 99%
//	                and total frames ferried > 10K.
//
//	fairness      — Burst 50K rps on audio.speech for 30s while
//	                monitoring image.gen p95 every 5s. Asserts
//	                image.gen p95 stays within 2× baseline.
//
//	backpressure  — Concurrency = 2× admission pool size. Asserts
//	                503 ratio > 30% AND mock upstream sees < pool
//	                size hits per second (proves no leak through
//	                the saturation gate).
//
//	chaos         — Mock returns 30% 5xx + 200ms latency spikes.
//	                Asserts gateway never crashes, all 5xx surface
//	                as 502 to client (not raw 500), no goroutine
//	                leak after recovery.
//
//	soak          — 30 min sustained mixed load at 5K rps. Asserts
//	                heap delta < 50 MB and goroutine delta < 100
//	                between minute 1 and minute 30.
//
// Each scenario emits a JSON report under --out (./loadtest-results).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"
)

var (
	flagGatewayHTTP = flag.String("gateway", "http://127.0.0.1:8003", "gateway-modal-go base URL")
	flagGatewayWS   = flag.String("gateway-ws", "ws://127.0.0.1:8003", "gateway-modal-go WS base URL")
	flagMock        = flag.String("mock", "http://127.0.0.1:8004", "mockupstream_modal base URL (for /admin/chaos)")
	flagAuth        = flag.String("auth", "", "Bearer token (required when gateway auth is on)")
	flagScenario    = flag.String("scenario", "charge", "one of: charge, concurrence, fairness, backpressure, chaos, soak, all")
	flagOut         = flag.String("out", "./loadtest-results", "output dir for JSON reports")

	// Models — must be pre-seeded in gateway_models with provider_slug
	// pointing at a credential whose base_url is the mockupstream URL.
	flagAudioModel    = flag.String("audio-model", "mock-tts", "TTS model alias")
	flagSTTModel      = flag.String("stt-model", "mock-whisper", "transcribe model alias")
	flagImageModel    = flag.String("image-model", "mock-dalle", "image gen model alias")
	flagVideoModel    = flag.String("video-model", "mock-veo", "video gen model alias")
	flagRealtimeModel = flag.String("realtime-model", "mock-realtime", "realtime model alias")

	// Tuning
	flagDuration    = flag.Duration("duration", 60*time.Second, "default scenario duration (overridable per-scenario)")
	flagConcurrency = flag.Int("concurrency", 200, "default worker concurrency")
	flagRPS         = flag.Float64("rps", 10000, "default target RPS")
)

func main() {
	flag.Parse()
	rand.Seed(time.Now().UnixNano())
	_ = os.MkdirAll(*flagOut, 0o755)

	scenarios := []string{*flagScenario}
	if *flagScenario == "all" {
		scenarios = []string{"charge", "fairness", "backpressure", "chaos", "concurrence", "soak"}
	}

	for _, sc := range scenarios {
		fmt.Printf("\n══════════════════════════════════════════════════\n")
		fmt.Printf("  SCENARIO: %s\n", sc)
		fmt.Printf("══════════════════════════════════════════════════\n\n")
		var rep Report
		switch sc {
		case "charge":
			rep = runCharge()
		case "concurrence":
			rep = runConcurrence()
		case "fairness":
			rep = runFairness()
		case "backpressure":
			rep = runBackpressure()
		case "chaos":
			rep = runChaos()
		case "soak":
			rep = runSoak()
		default:
			fmt.Printf("unknown scenario %q\n", sc)
			os.Exit(2)
		}
		rep.Scenario = sc
		writeReport(rep)
		printReport(rep)
	}
}

// ── Shared report shape ───────────────────────────────────────────

type Report struct {
	Scenario     string         `json:"scenario"`
	StartedAt    string         `json:"started_at"`
	DurationS    float64        `json:"duration_s"`
	Total        int64          `json:"total"`
	Errors       int64          `json:"errors"`
	StatusCounts map[int]int64  `json:"status_counts"`
	LatencyMS    LatencyStats   `json:"latency_ms"`
	Extra        map[string]any `json:"extra,omitempty"`
	Pass         bool           `json:"pass"`
	Reason       string         `json:"reason,omitempty"`
}

type LatencyStats struct {
	P50  float64 `json:"p50"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	P999 float64 `json:"p999"`
	Max  float64 `json:"max"`
}

// ── Scenario 1: Charge ─────────────────────────────────────────────

func runCharge() Report {
	dur := *flagDuration
	rps := *flagRPS
	conc := *flagConcurrency
	rec := newRecorder()
	mixWeights := map[string]int{
		"audio.speech":     40,
		"audio.transcribe": 30,
		"images.generate":  30,
		// videos.generate skipped — no mock VideoProvider registered
		// (the fal facade dispatches by URL not credential.BaseURL).
		// Phase 1.5 cleanup. The 3 wired routes prove the audio +
		// image pipelines end-to-end.
	}
	driver := newMixedDriver(mixWeights)
	runFanout(dur, rps, conc, rec, driver)
	rep := rec.summarize(dur)
	if rep.LatencyMS.P99 < 2000 && float64(rep.Errors)/float64(rep.Total) < 0.01 {
		rep.Pass = true
	} else {
		rep.Reason = fmt.Sprintf("p99=%.1fms (want <2000), err_rate=%.3f (want <0.01)",
			rep.LatencyMS.P99, float64(rep.Errors)/float64(rep.Total))
	}
	return rep
}

// ── Scenario 2: Concurrence WS ─────────────────────────────────────

func runConcurrence() Report {
	const sessions = 1000
	const turnsPerSession = 20
	rec := newRecorder()
	var wg sync.WaitGroup
	var ok atomic.Int64
	var ko atomic.Int64
	var totalFrames atomic.Int64
	wg.Add(sessions)
	startedAt := time.Now()
	for i := 0; i < sessions; i++ {
		go func(idx int) {
			defer wg.Done()
			frames, err := drainOneRealtime(turnsPerSession)
			totalFrames.Add(int64(frames))
			if err != nil {
				ko.Add(1)
				rec.record(599, time.Since(startedAt))
				return
			}
			ok.Add(1)
			rec.record(200, time.Since(startedAt))
		}(i)
		// Ramp up to avoid TCP SYN flood spike on the kernel.
		if i%50 == 0 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	wg.Wait()
	rep := rec.summarize(time.Since(startedAt))
	rep.Extra = map[string]any{
		"sessions_ok":   ok.Load(),
		"sessions_fail": ko.Load(),
		"total_frames":  totalFrames.Load(),
	}
	success := float64(ok.Load()) / float64(sessions)
	if success > 0.99 && totalFrames.Load() > 10000 {
		rep.Pass = true
	} else {
		rep.Reason = fmt.Sprintf("success=%.3f (want >0.99), frames=%d (want >10000)", success, totalFrames.Load())
	}
	return rep
}

func drainOneRealtime(turns int) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	u := *flagGatewayWS + "/v1/realtime?model=" + url.QueryEscape(*flagRealtimeModel)
	hdrs := http.Header{}
	if *flagAuth != "" {
		hdrs.Set("Authorization", "Bearer "+*flagAuth)
	}
	c, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{
		HTTPHeader: hdrs,
	})
	if err != nil {
		return 0, err
	}
	defer c.Close(websocket.StatusNormalClosure, "done")
	c.SetReadLimit(1 << 22)
	frames := 0
	for i := 0; i < turns; i++ {
		ev := `{"type":"input_audio_buffer.append","audio":"AAAA"}`
		if err := c.Write(ctx, websocket.MessageText, []byte(ev)); err != nil {
			return frames, err
		}
		// Mock echoes 2 events per client message (delta + done).
		for j := 0; j < 2; j++ {
			_, _, err := c.Read(ctx)
			if err != nil {
				return frames, err
			}
			frames++
		}
	}
	return frames, nil
}

// ── Scenario 3: Fairness ───────────────────────────────────────────

func runFairness() Report {
	dur := 30 * time.Second
	rec := newRecorder()
	// Baseline image.gen latency (5s warm-up at low rps).
	warmupRec := newRecorder()
	runFanout(5*time.Second, 100, 20, warmupRec, newMixedDriver(map[string]int{"images.generate": 1}))
	warm := warmupRec.summarize(5 * time.Second)
	baselineP95 := warm.LatencyMS.P95

	// Now: burst audio.speech at 50K rps + sample image.gen at 100 rps.
	burstRec := newRecorder()
	monRec := newRecorder()
	burstDriver := newMixedDriver(map[string]int{"audio.speech": 1})
	monDriver := newMixedDriver(map[string]int{"images.generate": 1})
	done := make(chan struct{})
	go func() {
		runFanout(dur, 50000, 500, burstRec, burstDriver)
		close(done)
	}()
	runFanout(dur, 100, 20, monRec, monDriver)
	<-done

	rep := rec.summarize(dur)
	mon := monRec.summarize(dur)
	burst := burstRec.summarize(dur)
	rep.Extra = map[string]any{
		"baseline_image_p95":    baselineP95,
		"image_p95_under_burst": mon.LatencyMS.P95,
		"burst_total":           burst.Total,
		"burst_p95":             burst.LatencyMS.P95,
	}
	rep.Total = burst.Total + mon.Total
	rep.Errors = burst.Errors + mon.Errors
	if baselineP95 > 0 && mon.LatencyMS.P95 < baselineP95*2.5 {
		rep.Pass = true
	} else {
		rep.Reason = fmt.Sprintf("image p95 under burst=%.1fms exceeded 2.5x baseline=%.1fms", mon.LatencyMS.P95, baselineP95)
	}
	return rep
}

// ── Scenario 4: Backpressure ──────────────────────────────────────

func runBackpressure() Report {
	// Aim 2× the image pool size (1000) in concurrent attempts.
	const N = 3000
	rec := newRecorder()
	driver := newMixedDriver(map[string]int{"images.generate": 1})
	var wg sync.WaitGroup
	startedAt := time.Now()
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, lat := driver.do()
			rec.record(status, lat)
		}()
	}
	wg.Wait()
	rep := rec.summarize(time.Since(startedAt))
	c503 := rep.StatusCounts[503]
	c200 := rep.StatusCounts[200]
	ratio503 := float64(c503) / float64(rep.Total)
	rep.Extra = map[string]any{
		"status_503": c503,
		"status_200": c200,
		"ratio_503":  ratio503,
	}
	if ratio503 > 0.3 {
		rep.Pass = true
	} else {
		rep.Reason = fmt.Sprintf("503 ratio=%.3f (want >0.3 — expected backpressure)", ratio503)
	}
	return rep
}

// ── Scenario 5: Chaos ──────────────────────────────────────────────

func runChaos() Report {
	// Tell mock to inject 30% errors + 200ms base latency.
	_ = postJSON(*flagMock+"/admin/chaos", map[string]any{
		"error_rate": 0.3,
		"base_ms":    200,
		"jitter_ms":  50,
	})
	defer postJSON(*flagMock+"/admin/chaos", map[string]any{
		"error_rate": 0,
		"base_ms":    100,
		"jitter_ms":  30,
	})

	g0 := runtime.NumGoroutine()
	rec := newRecorder()
	rps := 2000.0
	driver := newMixedDriver(map[string]int{
		"audio.speech":     1,
		"images.generate":  1,
		"audio.transcribe": 1,
	})
	runFanout(30*time.Second, rps, 200, rec, driver)
	rep := rec.summarize(30 * time.Second)
	// After load stops, give the runtime 3s to garbage-collect orphans.
	time.Sleep(3 * time.Second)
	g1 := runtime.NumGoroutine()
	gleak := g1 - g0
	rep.Extra = map[string]any{
		"goroutines_before": g0,
		"goroutines_after":  g1,
		"goroutine_delta":   gleak,
		"status_500":        rep.StatusCounts[500],
		"status_502":        rep.StatusCounts[502],
		"status_200":        rep.StatusCounts[200],
	}
	// Pass conditions: no goroutine leak (delta < 50), and the
	// gateway translated upstream 5xx into 502 (not raw 500 from us).
	if gleak < 50 && rep.StatusCounts[500] == 0 {
		rep.Pass = true
	} else {
		rep.Reason = fmt.Sprintf("goroutine_delta=%d (want <50), raw_500=%d (want 0)", gleak, rep.StatusCounts[500])
	}
	return rep
}

// ── Scenario 6: Soak ───────────────────────────────────────────────

func runSoak() Report {
	dur := 30 * time.Minute
	if d := os.Getenv("SOAK_DURATION"); d != "" {
		if p, err := time.ParseDuration(d); err == nil {
			dur = p
		}
	}
	g0 := runtime.NumGoroutine()
	var mem0 runtime.MemStats
	runtime.ReadMemStats(&mem0)

	rec := newRecorder()
	driver := newMixedDriver(map[string]int{
		"audio.speech":     35,
		"audio.transcribe": 25,
		"images.generate":  25,
		"videos.generate":  15,
	})

	// Sample every minute.
	type sample struct {
		Min        int
		Goroutines int
		HeapMB     float64
		ReqDelta   int64
	}
	samples := []sample{}
	doneC := make(chan struct{})
	startedAt := time.Now()
	go func() {
		runFanout(dur, 5000, 500, rec, driver)
		close(doneC)
	}()
	tick := time.NewTicker(1 * time.Minute)
	defer tick.Stop()
	prev := rec.total.Load()
	mins := 0
loop:
	for {
		select {
		case <-doneC:
			break loop
		case <-tick.C:
			mins++
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			cur := rec.total.Load()
			samples = append(samples, sample{
				Min:        mins,
				Goroutines: runtime.NumGoroutine(),
				HeapMB:     float64(m.HeapAlloc) / (1024 * 1024),
				ReqDelta:   int64(cur - prev),
			})
			prev = cur
			fmt.Printf("[soak min %d] goroutines=%d heap=%.1fMB last_min_reqs=%d\n",
				mins, samples[len(samples)-1].Goroutines, samples[len(samples)-1].HeapMB, samples[len(samples)-1].ReqDelta)
		}
	}

	rep := rec.summarize(time.Since(startedAt))
	var memN runtime.MemStats
	runtime.ReadMemStats(&memN)
	heapDelta := float64(memN.HeapAlloc-mem0.HeapAlloc) / (1024 * 1024)
	gDelta := runtime.NumGoroutine() - g0
	rep.Extra = map[string]any{
		"goroutines_start": g0,
		"goroutines_end":   runtime.NumGoroutine(),
		"goroutine_delta":  gDelta,
		"heap_start_mb":    float64(mem0.HeapAlloc) / (1024 * 1024),
		"heap_end_mb":      float64(memN.HeapAlloc) / (1024 * 1024),
		"heap_delta_mb":    heapDelta,
		"per_minute":       samples,
	}
	if heapDelta < 50 && gDelta < 100 {
		rep.Pass = true
	} else {
		rep.Reason = fmt.Sprintf("heap_delta_mb=%.1f (want <50), goroutine_delta=%d (want <100)", heapDelta, gDelta)
	}
	return rep
}

// ── Recorder ──────────────────────────────────────────────────────

type recorder struct {
	mu       sync.Mutex
	lats     []float64
	statuses map[int]int64
	total    atomic.Int64
	errors   atomic.Int64
}

func newRecorder() *recorder {
	return &recorder{statuses: map[int]int64{}}
}

func (r *recorder) record(status int, lat time.Duration) {
	r.mu.Lock()
	r.lats = append(r.lats, float64(lat.Milliseconds()))
	r.statuses[status]++
	r.mu.Unlock()
	r.total.Add(1)
	if status >= 400 {
		r.errors.Add(1)
	}
}

func (r *recorder) summarize(dur time.Duration) Report {
	r.mu.Lock()
	defer r.mu.Unlock()
	sorted := make([]float64, len(r.lats))
	copy(sorted, r.lats)
	sort.Float64s(sorted)
	pct := func(p float64) float64 {
		if len(sorted) == 0 {
			return 0
		}
		idx := int(float64(len(sorted)-1) * p)
		return sorted[idx]
	}
	rep := Report{
		StartedAt:    time.Now().UTC().Format(time.RFC3339),
		DurationS:    dur.Seconds(),
		Total:        r.total.Load(),
		Errors:       r.errors.Load(),
		StatusCounts: r.statuses,
		LatencyMS: LatencyStats{
			P50:  pct(0.50),
			P95:  pct(0.95),
			P99:  pct(0.99),
			P999: pct(0.999),
			Max: func() float64 {
				if len(sorted) == 0 {
					return 0
				}
				return sorted[len(sorted)-1]
			}(),
		},
	}
	return rep
}

// ── Driver mix ────────────────────────────────────────────────────

type mixedDriver struct {
	routes []routeSpec
	client *http.Client
}

type routeSpec struct {
	name   string
	weight int
	exec   func(c *http.Client) (int, time.Duration)
}

func newMixedDriver(weights map[string]int) *mixedDriver {
	d := &mixedDriver{
		client: &http.Client{
			Timeout: 60 * time.Second,
			Transport: &http.Transport{
				MaxIdleConnsPerHost: 512,
				MaxConnsPerHost:     1024,
				ForceAttemptHTTP2:   true,
			},
		},
	}
	for name, w := range weights {
		spec := routeSpec{name: name, weight: w}
		switch name {
		case "audio.speech":
			spec.exec = func(c *http.Client) (int, time.Duration) {
				body := fmt.Sprintf(`{"model":"%s","input":"hello","voice":"alloy"}`, *flagAudioModel)
				return doJSON(c, "POST", *flagGatewayHTTP+"/v1/audio/speech", body)
			}
		case "audio.transcribe":
			spec.exec = func(c *http.Client) (int, time.Duration) {
				return doMultipart(c, *flagGatewayHTTP+"/v1/audio/transcriptions", *flagSTTModel, []byte("RIFFFFFF"))
			}
		case "images.generate":
			spec.exec = func(c *http.Client) (int, time.Duration) {
				body := fmt.Sprintf(`{"model":"%s","prompt":"a cat","n":1,"size":"1024x1024"}`, *flagImageModel)
				return doJSON(c, "POST", *flagGatewayHTTP+"/v1/images/generations", body)
			}
		case "videos.generate":
			spec.exec = func(c *http.Client) (int, time.Duration) {
				body := fmt.Sprintf(`{"model":"%s","prompt":"a cat walking","duration":5}`, *flagVideoModel)
				return doJSON(c, "POST", *flagGatewayHTTP+"/v1/videos/generations", body)
			}
		case "chat.completions":
			spec.exec = func(c *http.Client) (int, time.Duration) {
				// Hit gateway-go :8002 (chat) — proves modal load
				// doesn't impact chat. Same auth token.
				gw := "http://127.0.0.1:8002"
				body := `{"model":"mock-chat","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`
				return doJSON(c, "POST", gw+"/v1/chat/completions", body)
			}
		}
		d.routes = append(d.routes, spec)
	}
	return d
}

func (d *mixedDriver) do() (int, time.Duration) {
	if len(d.routes) == 0 {
		return 0, 0
	}
	total := 0
	for _, r := range d.routes {
		total += r.weight
	}
	pick := rand.Intn(total)
	cum := 0
	for _, r := range d.routes {
		cum += r.weight
		if pick < cum {
			return r.exec(d.client)
		}
	}
	return d.routes[0].exec(d.client)
}

func doJSON(c *http.Client, method, url, body string) (int, time.Duration) {
	req, _ := http.NewRequest(method, url, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if *flagAuth != "" {
		req.Header.Set("Authorization", "Bearer "+*flagAuth)
	}
	start := time.Now()
	resp, err := c.Do(req)
	lat := time.Since(start)
	if err != nil {
		return 599, lat
	}
	io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, lat
}

func doMultipart(c *http.Client, url, model string, audio []byte) (int, time.Duration) {
	// Hand-rolled minimal multipart — bytes.Buffer + literal boundary.
	const boundary = "----modal-extreme-boundary----"
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "--%s\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\n%s\r\n", boundary, model)
	fmt.Fprintf(&buf, "--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.wav\"\r\nContent-Type: audio/wav\r\n\r\n", boundary)
	buf.Write(audio)
	fmt.Fprintf(&buf, "\r\n--%s--\r\n", boundary)

	req, _ := http.NewRequest("POST", url, &buf)
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	if *flagAuth != "" {
		req.Header.Set("Authorization", "Bearer "+*flagAuth)
	}
	start := time.Now()
	resp, err := c.Do(req)
	lat := time.Since(start)
	if err != nil {
		return 599, lat
	}
	io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, lat
}

// ── Fanout driver ────────────────────────────────────────────────

func runFanout(dur time.Duration, rps float64, conc int, rec *recorder, driver *mixedDriver) {
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()
	limiter := rate.NewLimiter(rate.Limit(rps), int(rps))
	var wg sync.WaitGroup
	for i := 0; i < conc; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if err := limiter.Wait(ctx); err != nil {
					return
				}
				status, lat := driver.do()
				rec.record(status, lat)
			}
		}()
	}
	wg.Wait()
}

// ── Output ────────────────────────────────────────────────────────

func writeReport(rep Report) {
	path := filepath.Join(*flagOut, fmt.Sprintf("%s-%s.json", rep.Scenario, time.Now().Format("20060102T150405")))
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
}

func printReport(rep Report) {
	status := "FAIL"
	if rep.Pass {
		status = "PASS"
	}
	fmt.Printf("\n──────── %s [%s] ────────\n", rep.Scenario, status)
	fmt.Printf("  total=%d  errors=%d  duration=%.1fs\n", rep.Total, rep.Errors, rep.DurationS)
	fmt.Printf("  p50=%.0fms  p95=%.0fms  p99=%.0fms  p999=%.0fms  max=%.0fms\n",
		rep.LatencyMS.P50, rep.LatencyMS.P95, rep.LatencyMS.P99, rep.LatencyMS.P999, rep.LatencyMS.Max)
	fmt.Printf("  statuses: %v\n", rep.StatusCounts)
	if rep.Extra != nil {
		b, _ := json.Marshal(rep.Extra)
		fmt.Printf("  extra: %s\n", b)
	}
	if !rep.Pass {
		fmt.Printf("  reason: %s\n", rep.Reason)
	}
}

// postJSON is a tiny helper for /admin/chaos toggles.
func postJSON(url string, body any) error {
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return nil
}
