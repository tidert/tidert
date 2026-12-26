package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/rs/zerolog/log"

	"github.com/tidert/tidert/gateway/internal/app"
	"github.com/tidert/tidert/gateway/internal/config"
	"github.com/tidert/tidert/gateway/internal/safego"
	"github.com/tidert/tidert/gateway/internal/telemetry"
)

func main() {
	if code, done := answerArgs(os.Args[1:], os.Stdout, os.Stderr); done {
		os.Exit(code)
	}
	cfg := config.Load()
	telemetry.InitLogger(cfg.LogLevel)

	log.Info().
		Str("addr", cfg.ListenAddr).
		Str("log_level", cfg.LogLevel).
		Msg("gateway-go starting")

	gw, err := app.Build(context.Background(), cfg)
	if err != nil {
		log.Fatal().Err(err).Msg("gateway init failed")
	}
	defer gw.Close()
	srv := gw.Server

	errCh := make(chan error, 1)
	// The HTTP server goroutine wraps ListenAndServe with safego so a
	// panic in the chi router setup / middleware wiring is logged
	// rather than tearing the process down. ListenAndServe itself
	// only ever returns errors (never panics on the happy path); the
	// recover() is defensive.
	safego.Go("http.ListenAndServe", func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	})

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	restart := false
	select {
	case sig := <-sigCh:
		log.Info().Str("signal", sig.String()).Msg("shutdown signal received")
	case <-gw.Restart:
		log.Info().Msg("restarting on the database chosen during setup")
		restart = true
	case err := <-errCh:
		log.Error().Err(err).Msg("server failed")
		gw.Close()
		os.Exit(1)
	}

	if err := srv.Shutdown(); err != nil {
		log.Error().Err(err).Msg("graceful shutdown error")
		gw.Close()
		os.Exit(1)
	}
	log.Info().Msg("gateway-go stopped cleanly")
	if restart {
		gw.Close()
		os.Exit(app.RestartExitCode)
	}
}
