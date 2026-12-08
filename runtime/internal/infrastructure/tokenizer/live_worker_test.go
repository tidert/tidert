package tokenizer_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/tokencount"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/tokenizer"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/worker"
)

func buildTokenizerWorker(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "worker-tokenizer")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", exe,
		"github.com/fluxrt/fluxrt/runtime/cmd/fluxrt-worker-tokenizer")
	cmd.Stdout = io.Discard
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build worker-tokenizer: %v", err)
	}
	return exe
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestLive_TokenizerWorker_CountsOverGRPC(t *testing.T) {
	if testing.Short() {
		t.Skip("live worker spawn skipped in -short")
	}
	exe := buildTokenizerWorker(t)

	m := worker.NewManager(quiet())
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = m.Stop(ctx)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := m.Spawn(ctx, worker.Spec{
		Kind:         tokenizer.Kind,
		Binary:       exe,
		Count:        2,
		StartTimeout: 10 * time.Second,
	}); err != nil {
		t.Fatalf("spawn: %v", err)
	}

	client := tokenizer.NewClient(m)
	texts := []string{
		"The quick brown fox jumps over the lazy dog.",
		"Another message with a few more tokens than the first one here.",
		"",
	}
	got, err := client.CountTotal(context.Background(), texts, "openai", "gpt-4o")
	if err != nil {
		t.Fatalf("CountTotal over gRPC: %v", err)
	}

	ref := tokencount.New()
	want := 0
	for _, txt := range texts {
		n, err := ref.Count(txt, "openai", "gpt-4o")
		if err != nil {
			t.Fatalf("ref.Count: %v", err)
		}
		want += n
	}
	if got != want {
		t.Fatalf("worker total=%d, want local-exact %d", got, want)
	}
	if got == 0 {
		t.Fatal("expected a non-zero token total")
	}
	t.Logf("PROVEN: out-of-process tokenizer worker (pool of 2) counted %d tokens over gRPC, exact match with local tiktoken", got)
}

func TestLive_TokenizerClient_GracefulWhenNoWorker(t *testing.T) {
	if _, err := tokenizer.NewClient(nil).CountTotal(context.Background(), []string{"hi"}, "openai", "gpt-4o"); err == nil {
		t.Error("nil manager must return an error, not nil")
	}
	if n, err := tokenizer.NewClient(nil).CountTotal(context.Background(), nil, "openai", "gpt-4o"); err != nil || n != 0 {
		t.Errorf("empty input must be 0/nil, got %d/%v", n, err)
	}

	m := worker.NewManager(quiet())
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = m.Stop(ctx)
	})
	c := tokenizer.NewClient(m).WithTimeout(2 * time.Second)
	done := make(chan error, 1)
	go func() {
		_, err := c.CountTotal(context.Background(), []string{"hello"}, "openai", "gpt-4o")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected an error when no worker is ready")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("CountTotal blocked with no worker — must fail fast, never hang the caller")
	}
}
