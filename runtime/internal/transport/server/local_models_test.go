package server

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestLocalModels_NeedNoWorkerBinary(t *testing.T) {
	cfg := config.Defaults()
	cfg.Workers.LLM.BinaryPath = filepath.Join(t.TempDir(), "absent")
	t.Setenv("PATH", t.TempDir())
	d := &Daemon{cfg: &cfg}
	if err := d.startLLMWorker(context.Background()); err != nil {
		t.Fatalf("models run in the daemon without a worker binary: %v", err)
	}
	t.Cleanup(d.llmService.Shutdown)
	if d.llmClient == nil {
		t.Fatal("no model client")
	}
}
