package main

import (
	"fmt"
	"os"

	"google.golang.org/grpc"

	"github.com/fluxrt/fluxrt/runtime/internal/application/tokencount"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/tokenizer"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

func main() {
	hs, err := worker.ReadEnvHandshake()
	if err != nil {
		fmt.Fprintf(os.Stderr, "worker-tokenizer: bad handshake: %v\n", err)
		os.Exit(2)
	}

	svc := tokenizer.NewServer(tokencount.New())

	bindAddr := os.Getenv("FLUXRT_WORKER_BIND")
	if bindAddr == "" {
		bindAddr = "127.0.0.1:0"
	}

	if err := worker.Run(worker.ServerConfig{
		Handshake: hs,
		BindAddr:  bindAddr,
		Register: func(s *grpc.Server) {
			tokenizer.RegisterService(s, svc)
		},
	}); err != nil {
		fmt.Fprintf(os.Stderr, "worker-tokenizer: run: %v\n", err)
		os.Exit(1)
	}
}
