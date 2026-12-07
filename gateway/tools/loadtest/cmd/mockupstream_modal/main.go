// mockupstream_modal serves OpenAI/Fal/Stability/ElevenLabs-compatible
// audio + image + video + realtime endpoints behind a single port so
// gateway-modal-go can exercise its full pipeline without burning
// real upstream tokens.
//
// Endpoints exposed:
//
//	POST /v1/audio/speech                 → audio/mpeg bytes (canned silence)
//	POST /v1/audio/transcriptions          → application/json text
//	POST /v1/audio/translations            → application/json text
//	POST /v1/images/generations            → application/json with b64_json
//	POST /v1/images/edits                  → application/json with b64_json
//	POST /v1/videos/generations            → application/json with video.url
//	POST /fal-ai/<model>                   → JSON image/video (Fal contract)
//	POST /v2beta/stable-image/generate/... → JSON b64 (Stability contract)
//	POST /v1/text-to-speech/<voice_id>     → audio/mpeg (ElevenLabs)
//	GET  /v1/realtime?model=...            → WebSocket upgrade + 1 fake session
//	GET  /healthz                          → 200 OK
//	POST /admin/chaos                      → toggle error_rate, latency, truncate
//
// Latency model: configurable base ± jitter (default 100ms ± 30ms).
// Failure injection: --error-rate (0..1) returns 500 on random fraction.
//
// Designed for the modal_extreme harness; not used in prod.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

var (
	flagListen   = flag.String("listen", ":8004", "listen address")
	flagBaseMs   = flag.Int("base-ms", 100, "median response latency in ms")
	flagJitterMs = flag.Int("jitter-ms", 30, "± latency jitter in ms")
	flagErrorRt  = flag.Float64("error-rate", 0, "fraction of responses returning 5xx (0..1)")
	flagLogEvery = flag.Int("log-every", 5000, "log a stats line every N requests")

	// Runtime-overridable error rate via POST /admin/chaos. Stored as
	// math.Float64bits packed in uint64 for lock-free reads.
	liveErrorRate atomic.Uint64
	liveBaseMs    atomic.Int64
	liveJitterMs  atomic.Int64

	// Counters for /admin/stats.
	cntTotal   atomic.Uint64
	cntByRoute = map[string]*atomic.Uint64{
		"audio.speech":     new(atomic.Uint64),
		"audio.transcribe": new(atomic.Uint64),
		"audio.translate":  new(atomic.Uint64),
		"images.generate":  new(atomic.Uint64),
		"images.edit":      new(atomic.Uint64),
		"videos.generate":  new(atomic.Uint64),
		"realtime.session": new(atomic.Uint64),
		"fal":              new(atomic.Uint64),
		"stability":        new(atomic.Uint64),
		"elevenlabs":       new(atomic.Uint64),
		"error":            new(atomic.Uint64),
	}

	// Pre-generated 1-second silence MP3 (320 KB) and 1×1 PNG so each
	// response is a flat memcpy — no per-request encoding cost
	// dominating the mock CPU.
	cannedMP3 []byte
	cannedPNG []byte
)

func main() {
	flag.Parse()
	liveErrorRate.Store(math.Float64bits(*flagErrorRt))
	liveBaseMs.Store(int64(*flagBaseMs))
	liveJitterMs.Store(int64(*flagJitterMs))

	cannedMP3 = makeSilenceMP3()
	cannedPNG = makeMinimalPNG()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/admin/chaos", chaosHandler)
	mux.HandleFunc("/admin/stats", statsHandler)

	// OpenAI-compat endpoints (the canonical surface)
	mux.HandleFunc("/v1/audio/speech", routedHandler("audio.speech", handleAudioSpeech))
	mux.HandleFunc("/v1/audio/transcriptions", routedHandler("audio.transcribe", handleTranscribe))
	mux.HandleFunc("/v1/audio/translations", routedHandler("audio.translate", handleTranscribe))
	mux.HandleFunc("/v1/images/generations", routedHandler("images.generate", handleImageGen))
	mux.HandleFunc("/v1/images/edits", routedHandler("images.edit", handleImageGen))
	mux.HandleFunc("/v1/videos/generations", routedHandler("videos.generate", handleVideoGen))
	mux.HandleFunc("/v1/realtime", realtimeHandler)
	// Vendor-specific paths
	mux.HandleFunc("/fal-ai/", routedHandler("fal", handleFal))
	mux.HandleFunc("/v2beta/stable-image/", routedHandler("stability", handleStability))
	mux.HandleFunc("/v1/text-to-speech/", routedHandler("elevenlabs", handleElevenlabs))

	srv := &http.Server{
		Addr:    *flagListen,
		Handler: mux,
	}
	fmt.Printf("[mockupstream_modal] listening on %s  base=%dms jitter=%dms err=%.2f\n",
		*flagListen, liveBaseMs.Load(), liveJitterMs.Load(), readErrorRate())
	if err := srv.ListenAndServe(); err != nil {
		fmt.Println("listen error:", err)
	}
}

func readErrorRate() float64 {
	return math.Float64frombits(liveErrorRate.Load())
}

// routedHandler wraps a leaf with: counter bump, latency sleep, error
// injection. Each route gets its OWN counter so /admin/stats can show
// the breakdown. Failed responses count under "error" too.
func routedHandler(route string, leaf func(w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cntTotal.Add(1)
		if c, ok := cntByRoute[route]; ok {
			c.Add(1)
		}
		// Latency sleep — clamp at 0 to avoid negative jitter outliers
		// blocking the runtime.
		sleep := sampleLatency()
		if sleep > 0 {
			t := time.NewTimer(sleep)
			select {
			case <-t.C:
			case <-r.Context().Done():
				t.Stop()
				return
			}
		}
		// Error injection
		if rand.Float64() < readErrorRate() {
			cntByRoute["error"].Add(1)
			http.Error(w, `{"error":{"type":"server_error","message":"mock injected 500"}}`, http.StatusInternalServerError)
			return
		}
		leaf(w, r)
	}
}

func sampleLatency() time.Duration {
	base := float64(liveBaseMs.Load())
	jitter := float64(liveJitterMs.Load())
	if jitter <= 0 {
		return time.Duration(base) * time.Millisecond
	}
	v := base + rand.NormFloat64()*jitter/3
	if v < 0 {
		v = 0
	}
	return time.Duration(v) * time.Millisecond
}

// ── Audio ──────────────────────────────────────────────────────────

func handleAudioSpeech(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "audio/mpeg")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(cannedMP3)
}

func handleTranscribe(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{
		"text":     "This is a mock transcription used for load testing.",
		"duration": 1.2,
		"language": "en",
	}
	writeJSON(w, http.StatusOK, body)
}

// ── Images ─────────────────────────────────────────────────────────

func handleImageGen(w http.ResponseWriter, r *http.Request) {
	b64 := base64.StdEncoding.EncodeToString(cannedPNG)
	body := map[string]any{
		"created": time.Now().Unix(),
		"data": []map[string]any{
			{"b64_json": b64, "revised_prompt": "mock revised prompt"},
		},
	}
	writeJSON(w, http.StatusOK, body)
}

// ── Videos ─────────────────────────────────────────────────────────

func handleVideoGen(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{
		"created": time.Now().Unix(),
		"video": map[string]any{
			"url":          "http://127.0.0.1:8004/static/mock-video.mp4",
			"content_type": "video/mp4",
			"duration":     5.0,
			"width":        1280,
			"height":       720,
		},
	}
	writeJSON(w, http.StatusOK, body)
}

// ── Fal ────────────────────────────────────────────────────────────

func handleFal(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	// Image vs video path heuristic — fal video models include 'veo'/'kling'/'luma' usually.
	if strings.Contains(path, "veo") || strings.Contains(path, "kling") || strings.Contains(path, "luma") {
		body := map[string]any{
			"video": map[string]any{
				"url":          "http://127.0.0.1:8004/static/mock-video.mp4",
				"content_type": "video/mp4",
				"duration":     5.0,
				"width":        1280,
				"height":       720,
			},
			"seed": 42,
		}
		writeJSON(w, http.StatusOK, body)
		return
	}
	body := map[string]any{
		"images": []map[string]any{
			{"url": "http://127.0.0.1:8004/static/mock-image.png", "content_type": "image/png", "width": 1024, "height": 1024},
		},
		"seed": 42,
	}
	writeJSON(w, http.StatusOK, body)
}

// ── Stability ──────────────────────────────────────────────────────

func handleStability(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{
		"image":         base64.StdEncoding.EncodeToString(cannedPNG),
		"seed":          42,
		"finish_reason": "SUCCESS",
	}
	writeJSON(w, http.StatusOK, body)
}

// ── ElevenLabs ─────────────────────────────────────────────────────

func handleElevenlabs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "audio/mpeg")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(cannedMP3)
}

// ── Realtime WS ────────────────────────────────────────────────────

func realtimeHandler(w http.ResponseWriter, r *http.Request) {
	cntTotal.Add(1)
	cntByRoute["realtime.session"].Add(1)
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer c.Close(websocket.StatusInternalError, "internal")
	c.SetReadLimit(1 << 22)

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// Emit session.created event immediately.
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"session.created","session":{"id":"mock_session"}}`))

	// Echo every event we receive back as a `response.done`-style event
	// with synthetic usage. Real OpenAI emits many event types; we just
	// ack with enough info to test the accounting hooks.
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"response.audio.delta","delta":"AAAA"}`))
		// One synthetic done per client message — simulates a turn.
		done := `{"type":"response.done","response":{"usage":{"input_tokens":42,"output_tokens":58,"total_tokens":100}},"echo_len":` + fmt.Sprint(len(data)) + `}`
		_ = c.Write(ctx, websocket.MessageText, []byte(done))
	}
}

// ── Admin ──────────────────────────────────────────────────────────

func chaosHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ErrorRate *float64 `json:"error_rate"`
		BaseMs    *int     `json:"base_ms"`
		JitterMs  *int     `json:"jitter_ms"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.ErrorRate != nil {
		liveErrorRate.Store(math.Float64bits(*body.ErrorRate))
	}
	if body.BaseMs != nil {
		liveBaseMs.Store(int64(*body.BaseMs))
	}
	if body.JitterMs != nil {
		liveJitterMs.Store(int64(*body.JitterMs))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"error_rate": readErrorRate(),
		"base_ms":    liveBaseMs.Load(),
		"jitter_ms":  liveJitterMs.Load(),
	})
}

func statsHandler(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"total": cntTotal.Load()}
	for k, v := range cntByRoute {
		out[k] = v.Load()
	}
	writeJSON(w, http.StatusOK, out)
}

// ── Helpers ────────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// makeSilenceMP3 returns 0.1s of mostly silence as a valid-looking MP3
// header + filler. We don't need a real decoder-valid file — just a
// few hundred bytes the client treats as audio bytes.
func makeSilenceMP3() []byte {
	const id3 = "ID3\x03\x00\x00\x00\x00\x00\x00"
	buf := make([]byte, 0, 4096)
	buf = append(buf, []byte(id3)...)
	for i := 0; i < 256; i++ {
		buf = append(buf, 0xFF, 0xFB, 0x90, 0x44)
		buf = append(buf, make([]byte, 12)...)
	}
	return buf
}

// makeMinimalPNG returns the tiny valid 1×1 transparent PNG (~67 bytes).
func makeMinimalPNG() []byte {
	// Hand-crafted minimum: signature + IHDR + IDAT + IEND.
	return []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, // PNG sig
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52, // IHDR len + tag
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, // w=1 h=1
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
		0x89,                                           // ihdr data + crc
		0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41, 0x54, // IDAT len + tag
		0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01, // zlib
		0x0D, 0x0A, 0x2D, 0xB4, // idat crc
		0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82, // IEND
	}
}
