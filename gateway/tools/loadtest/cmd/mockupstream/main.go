// mockupstream serves an OpenAI-compatible /v1/chat/completions endpoint
// that returns a canned response after a configurable latency. The
// gateway can be pointed at this server to load-test the full HTTP
// pipeline (middleware → routing picker → dispatch → response adapter)
// WITHOUT burning real upstream tokens or hitting OpenAI rate limits.
//
// Latency model: by default the server replies after a normally-
// distributed delay around 150 ms ± 50 ms. Override with --base-ms /
// --jitter-ms to emulate other providers (e.g. 30/10 for Groq, 800/200
// for Anthropic claude-opus on a bad day).
//
// Failure injection: --error-rate (0..1) makes that fraction of
// responses return HTTP 500 so the gateway's failover path is exercised.
//
// Usage:
//
//	go run ./tools/loadtest/cmd/mockupstream --listen :9001 --base-ms 150
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"sync/atomic"
	"time"
)

var (
	flagListen    = flag.String("listen", ":9001", "listen address")
	flagBaseMs    = flag.Int("base-ms", 150, "median response latency in ms")
	flagJitterMs  = flag.Int("jitter-ms", 50, "± latency jitter (normal-ish) in ms")
	flagErrorRate = flag.Float64("error-rate", 0, "fraction of responses returning 500 (0..1)")
	// liveTruncate forces SSE responses to close mid-stream WITHOUT
	// emitting a terminal finish_reason. Triggers the gateway's
	// upstream_truncated detection. Runtime-flippable via
	// POST /admin/chaos {"truncate": true}.
	liveTruncate atomic.Bool

	// liveErrorRate is the runtime-overridable rate, packed as
	// math.Float64bits in a uint64 for lock-free atomic access. The
	// chaos test driver flips this via POST /admin/chaos to simulate
	// upstream outages without restarting the mock.
	liveErrorRate atomic.Uint64
)

const cannedReply = "Voici une réponse synthétique générée par le mock upstream. " +
	"Elle est utilisée pour load-tester la gateway sans consommer de vrais tokens. " +
	"La longueur est choisie pour simuler ~50 tokens de complétion typique."

type usageDelta struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type choice struct {
	Index        int            `json:"index"`
	Message      map[string]any `json:"message"`
	FinishReason string         `json:"finish_reason"`
}

type cannedResponse struct {
	ID      string     `json:"id"`
	Object  string     `json:"object"`
	Created int64      `json:"created"`
	Model   string     `json:"model"`
	Choices []choice   `json:"choices"`
	Usage   usageDelta `json:"usage"`
}

func sampleLatency() time.Duration {
	if *flagJitterMs <= 0 {
		return time.Duration(*flagBaseMs) * time.Millisecond
	}
	v := float64(*flagBaseMs) + rand.NormFloat64()*float64(*flagJitterMs)/3
	if v < 0 {
		v = 0
	}
	return time.Duration(v) * time.Millisecond
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	time.Sleep(sampleLatency())

	rate := math.Float64frombits(liveErrorRate.Load())
	if rate > 0 && rand.Float64() < rate {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"error":{"message":"mock injected failure","type":"upstream_error"}}`))
		return
	}

	var body struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	model := body.Model
	if model == "" {
		model = "mock-model"
	}

	// Streaming branch: emit OpenAI-compatible SSE chunks. If
	// liveTruncate is set, close mid-stream WITHOUT a terminal
	// finish_reason — that's exactly the situation the gateway's
	// upstream_truncated detector is supposed to surface.
	if body.Stream {
		streamSSE(w, r, model, liveTruncate.Load())
		return
	}

	resp := cannedResponse{
		ID:      fmt.Sprintf("chatcmpl-mock-%d", time.Now().UnixNano()),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: []choice{{
			Index: 0,
			Message: map[string]any{
				"role":    "assistant",
				"content": cannedReply,
			},
			FinishReason: "stop",
		}},
		Usage: usageDelta{
			PromptTokens:     20,
			CompletionTokens: 50,
			TotalTokens:      70,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// streamSSE writes OpenAI-style chat-completion stream chunks. The
// "truncate" branch flushes 2 content deltas then closes the
// connection WITHOUT emitting a finish_reason — Bifrost will see the
// channel close, surface it to our handler, which fires the
// upstream_truncated path.
func streamSSE(w http.ResponseWriter, r *http.Request, model string, truncate bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(200)

	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}

	id := fmt.Sprintf("chatcmpl-mock-%d", time.Now().UnixNano())
	created := time.Now().Unix()

	chunk := func(delta string, finish string) {
		obj := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         map[string]any{"role": "assistant", "content": delta},
				"finish_reason": nil,
			}},
		}
		if finish != "" {
			obj["choices"].([]map[string]any)[0]["finish_reason"] = finish
		}
		raw, _ := json.Marshal(obj)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
		flusher.Flush()
	}

	// 2 content chunks then either finish OR abrupt close.
	chunk("Voici", "")
	time.Sleep(30 * time.Millisecond)
	chunk(" une réponse partielle", "")
	time.Sleep(30 * time.Millisecond)
	if truncate {
		// Slam the connection shut — no finish_reason chunk, no [DONE].
		// In real upstream incidents this would be a TCP RST or a
		// proxy timeout. From the gateway's view: the response body
		// reader hits EOF before parsing a terminal frame.
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
		return
	}
	chunk(" et complète.", "stop")
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	flusher.Flush()
}

func handleModels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"mock-model","object":"model","owned_by":"loadtest"}]}`))
}

func handleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	time.Sleep(sampleLatency())
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{
	  "id": "msg_mock",
	  "type": "message",
	  "role": "assistant",
	  "model": "mock-claude",
	  "content": [{"type":"text","text":"mock response"}],
	  "stop_reason": "end_turn",
	  "usage": {"input_tokens": 20, "output_tokens": 50}
	}`))
}

func main() {
	flag.Parse()
	rand.Seed(time.Now().UnixNano())
	liveErrorRate.Store(math.Float64bits(*flagErrorRate))

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ok"))
	})

	// OpenAI-compat. Bifrost custom-provider dispatcher treats the
	// configured base_url as already containing /v1 and appends just
	// "/chat/completions"; the /v1/* aliases below cover other clients
	// (LiteLLM, Anthropic-via-OpenAI shim).
	mux.HandleFunc("/chat/completions", handleChat)
	mux.HandleFunc("/v1/chat/completions", handleChat)
	mux.HandleFunc("/models", handleModels)
	mux.HandleFunc("/v1/models", handleModels)

	// Anthropic native (used by the route prober when probing an
	// Anthropic-shaped provider).
	mux.HandleFunc("/v1/messages", handleAnthropicMessages)

	// Runtime chaos control: POST {"error_rate": 1.0} flips ALL chat
	// responses to 500. Used by the chaos test driver to simulate a
	// mid-flight upstream outage and measure gateway MTTR.
	mux.HandleFunc("/admin/chaos", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		var body struct {
			ErrorRate *float64 `json:"error_rate,omitempty"`
			Truncate  *bool    `json:"truncate,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(400)
			return
		}
		if body.ErrorRate != nil {
			v := *body.ErrorRate
			if v < 0 {
				v = 0
			}
			if v > 1 {
				v = 1
			}
			liveErrorRate.Store(math.Float64bits(v))
			fmt.Printf("chaos: error_rate set to %.2f\n", v)
		}
		if body.Truncate != nil {
			liveTruncate.Store(*body.Truncate)
			fmt.Printf("chaos: truncate set to %v\n", *body.Truncate)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error_rate": math.Float64frombits(liveErrorRate.Load()),
			"truncate":   liveTruncate.Load(),
		})
	})

	// Catch-all logger so we can see what the gateway sends if a path
	// doesn't match — diagnostic only.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Printf("UNHANDLED %s %s\n", r.Method, r.URL.Path)
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":"unhandled path"}`))
	})

	fmt.Printf("mock upstream listening on %s (base=%dms ± %dms, errors=%.2f%%)\n",
		*flagListen, *flagBaseMs, *flagJitterMs, *flagErrorRate*100)
	if err := http.ListenAndServe(*flagListen, mux); err != nil {
		fmt.Println("server error:", err)
	}
}
