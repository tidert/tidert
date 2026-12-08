package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

func main() {
	hs, err := worker.ReadEnvHandshake()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dummy: bad handshake: %v\n", err)
		os.Exit(2)
	}

	if d := os.Getenv("DUMMY_STARTUP_DELAY_MS"); d != "" {
		if n, err := strconv.Atoi(d); err == nil && n > 0 {
			time.Sleep(time.Duration(n) * time.Millisecond)
		}
	}

	if os.Getenv("DUMMY_CRASH_ON_START") == "1" {
		os.Exit(99)
	}

	if d := os.Getenv("DUMMY_EXIT_AFTER_MS"); d != "" {
		if n, err := strconv.Atoi(d); err == nil && n > 0 {
			go func() {
				time.Sleep(time.Duration(n) * time.Millisecond)
				os.Exit(0)
			}()
		}
	}

	if err := worker.Run(worker.ServerConfig{
		Handshake: hs,
		BindAddr:  worker.BindAddrFromEnv(),
		Register:  nil,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "dummy: run: %v\n", err)
		os.Exit(1)
	}
}
