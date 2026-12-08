package server

import (
	"os"
	"path/filepath"
	"testing"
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
