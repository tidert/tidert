package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/config"
)

func TestBundleKnowledgeBytesCountsOnlyKnowledge(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string, n int) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Knowledge files (counted):
	write("reference/a.md", 100)
	write("reference/sub/b.txt", 50)
	write("templates/workspace-seed/files/seed.md", 30)
	// NOT knowledge (ignored): app.yaml, a real template pack, web build.
	write("app.yaml", 9999)
	write("templates/landing/files/index.html", 9999)
	write("web/dist/bundle.js", 9999)

	if got := bundleKnowledgeBytes(dir, nil); got != 180 {
		t.Fatalf("bundleKnowledgeBytes = %d, want 180 (only docs/ + workspace-seed)", got)
	}
	// Skipping a path (an incoming save overwrites it) excludes it from the base.
	skip := map[string]bool{"reference/a.md": true}
	if got := bundleKnowledgeBytes(dir, skip); got != 80 {
		t.Fatalf("with skip = %d, want 80 (100-byte a.md excluded)", got)
	}
}

func TestIsBundleKnowledgePath(t *testing.T) {
	yes := []string{"reference/a.md", "reference/sub/b.txt", "templates/workspace-seed/files/x.md"}
	// docs/ is an app's OWN documentation — must NOT be confused with reference/.
	no := []string{"app.yaml", "web/dist/index.html", "templates/landing/files/x.html", "prompts/main.md", "docs/readme.md"}
	for _, p := range yes {
		if !isBundleKnowledgePath(p) {
			t.Errorf("%q should be bundle-knowledge", p)
		}
	}
	for _, p := range no {
		if isBundleKnowledgePath(p) {
			t.Errorf("%q should NOT be bundle-knowledge", p)
		}
	}
}

func TestBundleQuotaOverChecks(t *testing.T) {
	q := bundleQuota{MaxFileBytes: 1 * mib, MaxTotalBytes: 10 * mib}
	if q.overFile(2*mib) == "" {
		t.Error("expected oversized-file refusal")
	}
	if q.overFile(512*1024) != "" {
		t.Error("a small file must be allowed")
	}
	if q.overTotal(11*mib) == "" {
		t.Error("expected total refusal")
	}
	if q.overTotal(9*mib) != "" {
		t.Error("under total must be allowed")
	}
}

func TestBundleQuotaFor(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Quotas: testQuotas()}}
	d.cfg.Auth.Enabled = true

	free := &VerifierClaims{UserID: "u_bf", Raw: map[string]any{"plan_tier": "free"}}
	r := httptest.NewRequest("GET", "/api/builder/apps/x/knowledge-quota", nil)
	r = r.WithContext(withClaims(withUserID(r.Context(), "u_bf"), free))
	if plan, q := d.bundleQuotaFor(r); plan != "free" || q != (bundleQuota{MaxFileBytes: 1 * mib, MaxTotalBytes: 10 * mib}) {
		t.Fatalf("free: got plan=%q quota=%+v", plan, q)
	}

	admin := &VerifierClaims{UserID: "u_ba", Roles: []string{"admin"}, Raw: map[string]any{"plan_tier": "free"}}
	r2 := httptest.NewRequest("GET", "/x", nil)
	r2 = r2.WithContext(withClaims(withUserID(r2.Context(), "u_ba"), admin))
	if _, q := d.bundleQuotaFor(r2); q != bundleQuotaUnlimited {
		t.Fatalf("admin should be unlimited, got %+v", q)
	}

	dSelf := &Daemon{cfg: &config.Config{}}
	dSelf.cfg.Auth.Enabled = false
	r3 := httptest.NewRequest("GET", "/x", nil)
	if plan, q := dSelf.bundleQuotaFor(r3); plan != "self-host" || q != bundleQuotaUnlimited {
		t.Fatalf("self-host should be unlimited, got plan=%q %+v", plan, q)
	}
}
