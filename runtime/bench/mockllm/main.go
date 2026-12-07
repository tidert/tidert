// Command mockllm is a deterministic OpenAI-compatible model for benchmarks.
//
// Every conversation plays the same two model calls: the first asks for one
// tool call, the second answers once the tool result is in. The time spent
// "thinking" is set with -latency, so a benchmark measures the runtime and
// not a provider. It also serves the tool itself at GET /tool.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type toolDef struct {
	Type     string `json:"type"`
	Function struct {
		Name string `json:"name"`
	} `json:"function"`
}

type chatRequest struct {
	Model    string    `json:"model"`
	Messages []message `json:"messages"`
	Tools    []toolDef `json:"tools"`
	Stream   bool      `json:"stream"`
}

type server struct {
	latency  time.Duration
	toolURL  string
	args     string
	verbose  bool
	match    []string
	calls    atomic.Int64
	toolHits atomic.Int64
	seq      atomic.Int64
}

func main() {
	addr := flag.String("addr", "127.0.0.1:9101", "listen address")
	latency := flag.Duration("latency", 0, "time each model call takes")
	toolURL := flag.String("tool-url", "", "URL the tool call asks for (default http://<addr>/tool)")
	match := flag.String("tool", "http.get,http__get,http_get,lookup", "comma-separated tool names to call, first found wins; a name also matches a tool that ends with it after a separator (shop__list_orders for list_orders)")
	args := flag.String("args", "", "JSON arguments of the tool call (default {\"url\": <tool-url>})")
	verbose := flag.Bool("v", false, "log the tools each model call offers and the one it calls")
	flag.Parse()

	s := &server{latency: *latency, toolURL: *toolURL, args: *args, verbose: *verbose, match: strings.Split(*match, ",")}
	if s.toolURL == "" {
		s.toolURL = "http://" + *addr + "/tool"
	}
	if s.args == "" {
		b, _ := json.Marshal(map[string]string{"url": s.toolURL})
		s.args = string(b)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", s.chat)
	mux.HandleFunc("POST /chat/completions", s.chat)
	mux.HandleFunc("GET /v1/models", s.models)
	mux.HandleFunc("GET /models", s.models)
	mux.HandleFunc("GET /tool", s.tool)
	mux.HandleFunc("GET /stats", s.stats)
	log.Printf("mockllm on %s, latency %s, tool %s", *addr, s.latency, s.toolURL)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

func (s *server) models(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"object": "list", "data": []map[string]any{{"id": "mock", "object": "model", "owned_by": "bench"}}})
}

func (s *server) tool(w http.ResponseWriter, _ *http.Request) {
	s.toolHits.Add(1)
	writeJSON(w, map[string]any{"item": "rice", "price": 42, "in_stock": true})
}

func (s *server) stats(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"model_calls": s.calls.Load(), "tool_calls": s.toolHits.Load()})
}

// pickTool returns the tool to call, or "" when the answer is due: after a
// tool result, or when no known tool is offered.
func (s *server) pickTool(req chatRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		switch req.Messages[i].Role {
		case "tool":
			return ""
		case "user":
			i = -1
		}
	}
	for _, want := range s.match {
		want = strings.TrimSpace(want)
		for _, t := range req.Tools {
			if t.Function.Name == want {
				return t.Function.Name
			}
		}
		for _, t := range req.Tools {
			name := t.Function.Name
			if strings.HasSuffix(name, want) && len(name) > len(want) && strings.ContainsRune("_.-", rune(name[len(name)-len(want)-1])) {
				return name
			}
		}
	}
	return ""
}

func (s *server) chat(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.calls.Add(1)
	if s.latency > 0 {
		time.Sleep(s.latency)
	}
	id := fmt.Sprintf("chatcmpl-%d", s.seq.Add(1))
	toolName := s.pickTool(req)
	if s.verbose {
		names := make([]string, 0, len(req.Tools))
		for _, t := range req.Tools {
			names = append(names, t.Function.Name)
		}
		log.Printf("model call: tools offered %v, calls %q", names, toolName)
	}
	args := s.args
	usage := map[string]int{"prompt_tokens": 50, "completion_tokens": 10, "total_tokens": 60}

	if !req.Stream {
		msg := map[string]any{"role": "assistant", "content": "Rice is in stock at 42."}
		finish := "stop"
		if toolName != "" {
			msg = map[string]any{"role": "assistant", "content": nil, "tool_calls": []map[string]any{{
				"id": id + "-call", "type": "function",
				"function": map[string]any{"name": toolName, "arguments": args},
			}}}
			finish = "tool_calls"
		}
		writeJSON(w, map[string]any{
			"id": id, "object": "chat.completion", "created": time.Now().Unix(), "model": req.Model,
			"choices": []map[string]any{{"index": 0, "message": msg, "finish_reason": finish}},
			"usage":   usage,
		})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fl, _ := w.(http.Flusher)
	send := func(delta map[string]any, finish any, withUsage bool) {
		chunk := map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": req.Model,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
		}
		if withUsage {
			chunk["usage"] = usage
		}
		b, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
	}
	send(map[string]any{"role": "assistant"}, nil, false)
	if toolName != "" {
		send(map[string]any{"tool_calls": []map[string]any{{
			"index": 0, "id": id + "-call", "type": "function",
			"function": map[string]any{"name": toolName, "arguments": args},
		}}}, nil, false)
		send(map[string]any{}, "tool_calls", true)
	} else {
		for _, part := range []string{"Rice is ", "in stock ", "at 42."} {
			send(map[string]any{"content": part}, nil, false)
		}
		send(map[string]any{}, "stop", true)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
