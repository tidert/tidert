package server

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tidert/tidert/runtime/internal/platform/config"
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
	t.Setenv("TIDE_BG_OPS_TOKEN", "")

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

func TestStartBackgroundSupervisor_PropagatesAuthURL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script helper requires POSIX sh")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("TIDE_BG_AUTH_URL", "")

	outPath := filepath.Join(dir, "captured-env.txt")
	binPath := filepath.Join(dir, "fake-tide-background")
	script := "#!/bin/sh\nprintf 'auth_url=%s\\n' \"$TIDE_BG_AUTH_URL\" > \"" + outPath + "\"\nsleep 5\n"
	if err := os.WriteFile(binPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d := &Daemon{
		cfg: &config.Config{
			Background: config.Background{
				Manage:   true,
				Binary:   binPath,
				AuthURL:  "http://127.0.0.1:19090",
				OpsToken: "ops-token-test",
			},
		},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	d.startBackgroundSupervisor(ctx)

	var captured string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(outPath); err == nil && len(raw) > 0 {
			captured = strings.TrimSpace(string(raw))
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()

	if captured != "auth_url=http://127.0.0.1:19090" {
		t.Fatalf("expected TIDE_BG_AUTH_URL propagated to managed background process, got %q", captured)
	}
}
