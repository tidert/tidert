package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/grpc"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/embeddings"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

func main() {
	hs, err := worker.ReadEnvHandshake()
	if err != nil {
		fmt.Fprintf(os.Stderr, "worker-embeddings: bad handshake: %v\n", err)
		os.Exit(2)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	mgr := embeddings.NewManager(modelsBaseDir(), embedMode(), quantized(), log)
	defer mgr.Close()

	model, dim, err := mgr.DefaultModel(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "worker-embeddings: default model init: %v\n", err)
		os.Exit(3)
	}
	fmt.Fprintf(os.Stderr, "worker-embeddings: mode=%s default-model=%s dim=%d\n", embedMode(), model, dim)

	svc := embeddings.NewServer(mgr)

	bindAddr := os.Getenv("FLUXRT_WORKER_BIND")
	if bindAddr == "" {
		bindAddr = "127.0.0.1:0"
	}

	if err := worker.Run(worker.ServerConfig{
		Handshake: hs,
		BindAddr:  bindAddr,
		Register: func(s *grpc.Server) {
			embeddings.RegisterService(s, svc)
		},
	}); err != nil {
		fmt.Fprintf(os.Stderr, "worker-embeddings: run: %v\n", err)
		os.Exit(1)
	}
}

func embedMode() embeddings.Mode {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FLUXRT_EMBED_BACKEND"))) {
	case "deterministic", "fallback", "mock":
		return embeddings.ModeDeterministic
	case "onnx":
		return embeddings.ModeONNX
	default:
		return embeddings.ModeAuto
	}
}

func modelsBaseDir() string {
	if base := strings.TrimSpace(os.Getenv("FLUXRT_EMBED_MODELS_DIR")); base != "" {
		return base
	}
	if legacy := strings.TrimSpace(os.Getenv("FLUXRT_EMBED_MODEL_DIR")); legacy != "" {
		return filepath.Dir(legacy)
	}
	return ""
}

func quantized() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FLUXRT_EMBED_QUANTIZED"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}
