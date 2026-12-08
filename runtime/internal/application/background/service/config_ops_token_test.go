package service

import (
	"os"
	"path/filepath"
	"testing"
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

func TestFromEnv_AutoProvisionsOpsTokenWhenUnset(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FLUXRT_BG_OPS_TOKEN", "")

	cfg := FromEnv()
	if cfg.OpsToken == "" {
		t.Fatal("FromEnv must auto-provision an ops token when FLUXRT_BG_OPS_TOKEN is unset")
	}
}

func TestFromEnv_RespectsExplicitOpsToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FLUXRT_BG_OPS_TOKEN", "explicit-token-value")

	cfg := FromEnv()
	if cfg.OpsToken != "explicit-token-value" {
		t.Fatalf("FromEnv must not override an explicitly configured token, got %q", cfg.OpsToken)
	}
}
