package workdir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureVitePreviewConfig_AddsBaseAndBuild(t *testing.T) {
	wd := t.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "package.json"), []byte(`{
  "scripts": {
    "dev": "vite",
    "build": "tsc -b && vite build"
  },
  "devDependencies": { "vite": "^5.0.0" }
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "vite.config.ts"), []byte(`import { defineConfig } from "vite"
export default defineConfig({
  plugins: [],
})
`), 0o644); err != nil {
		t.Fatal(err)
	}

	EnsureVitePreviewConfig(wd)

	cfg, err := os.ReadFile(filepath.Join(wd, "vite.config.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), `base: './'`) {
		t.Fatalf("expected base: './', got:\n%s", cfg)
	}
	pkg, err := os.ReadFile(filepath.Join(wd, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(pkg), `"build": "vite build"`) {
		t.Fatalf("expected vite-only build, got:\n%s", pkg)
	}
	if !strings.Contains(string(pkg), `"typecheck": "tsc -b"`) {
		t.Fatalf("expected typecheck script, got:\n%s", pkg)
	}

	EnsureVitePreviewConfig(wd)
	cfg2, _ := os.ReadFile(filepath.Join(wd, "vite.config.ts"))
	if strings.Count(string(cfg2), `base: './'`) != 1 {
		t.Fatalf("base patched twice:\n%s", cfg2)
	}
}

func TestEnsureVitePreviewConfig_NoOpWithoutVite(t *testing.T) {
	wd := t.TempDir()
	_ = os.WriteFile(filepath.Join(wd, "package.json"), []byte(`{"dependencies":{"react":"19"}}`), 0o644)
	EnsureVitePreviewConfig(wd)
}
