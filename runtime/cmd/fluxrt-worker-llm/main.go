package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
	llmbifrost "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm/bifrost"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

func main() {
	hs, err := worker.ReadEnvHandshake()
	if err != nil {
		fmt.Fprintf(os.Stderr, "worker-llm: bad handshake: %v\n", err)
		os.Exit(2)
	}

	cfg := llmbifrost.Config{
		GatewayURL:             os.Getenv("FLUXRT_LLM_GATEWAY_URL"),
		AppNamespace:           os.Getenv("FLUXRT_LLM_APP_NAMESPACE"),
		ServiceSecret:          firstEnv("FLUXRT_GATEWAY_SERVICE_SECRET", "FLUXRT_PHONE_BILLING_SECRET"),
		Concurrency:            envInt("FLUXRT_LLM_CONCURRENCY", 4096),
		BufferSize:             envInt("FLUXRT_LLM_BUFFER", 16384),
		PerProviderConcurrency: envIntMap("FLUXRT_LLM_PER_PROVIDER_CONCURRENCY"),
		PerProviderBufferSize:  envIntMap("FLUXRT_LLM_PER_PROVIDER_BUFFER"),
		CBThreshold:            envInt("FLUXRT_LLM_CB_THRESHOLD", 0),
		CBWindow:               envDur("FLUXRT_LLM_CB_WINDOW", 0),
		CBOpenFor:              envDur("FLUXRT_LLM_CB_OPEN_FOR", 0),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc, err := llmbifrost.NewService(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "worker-llm: bifrost init: %v\n", err)
		os.Exit(3)
	}
	defer func() {
		cancel()
		done := make(chan struct{})
		go func() {
			svc.Shutdown()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}()

	bindAddr := os.Getenv("FLUXRT_WORKER_BIND")
	if bindAddr == "" {
		bindAddr = "127.0.0.1:0"
	}

	if err := worker.Run(worker.ServerConfig{
		Handshake: hs,
		BindAddr:  bindAddr,
		Register: func(s *grpc.Server) {
			llm.RegisterService(s, svc)
		},
	}); err != nil {
		fmt.Fprintf(os.Stderr, "worker-llm: run: %v\n", err)
		os.Exit(1)
	}
}

func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func envDur(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		fmt.Fprintf(os.Stderr, "worker-llm: ignoring malformed %s=%q: %v\n", key, v, err)
		return def
	}
	return d
}

func envIntMap(key string) map[string]int {
	v := os.Getenv(key)
	if v == "" {
		return nil
	}
	out := map[string]int{}
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		fmt.Fprintf(os.Stderr, "worker-llm: ignoring malformed %s: %v\n", key, err)
		return nil
	}
	return out
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}
