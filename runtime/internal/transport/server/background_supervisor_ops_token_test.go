package server

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/config"
)

func TestLoadOrCreateOpsToken_PersistsAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bg-ops.token")

	tok1, err := loadOrCreateOpsToken(path)
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	if tok1 == "" {
		t.Fatal("generated token must not be empty")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("token file not written: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("token file must be 0600, got %o", perm)
	}

	tok2, err := loadOrCreateOpsToken(path)
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if tok2 != tok1 {
		t.Fatalf("second call must return the same persisted token, got %q vs %q", tok2, tok1)
	}
}

func TestStartBackgroundSupervisor_AutoProvisionsOpsTokenWhenUnset(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FLUXRT_BG_OPS_TOKEN", "")

	d := &Daemon{
		cfg: &config.Config{
			Background: config.Background{
				Manage: true,
				Binary: filepath.Join(t.TempDir(), "does-not-exist"),
			},
		},
		logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}

	if d.cfg.Background.OpsToken != "" {
		t.Fatal("test setup: OpsToken must start empty")
	}
	d.startBackgroundSupervisor(t.Context())

	if d.cfg.Background.OpsToken == "" {
		t.Fatal("startBackgroundSupervisor must auto-provision an ops token when none is configured")
	}
}
