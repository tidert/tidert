package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPreviewEntry_FindsASiteFiledDeepAndTheChosenOne(t *testing.T) {
	wd := t.TempDir()
	write := func(rel string, at time.Time) {
		p := filepath.Join(wd, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("<html><body>ok</body></html>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	write("Projets/Ancien site/index.html", now.Add(-time.Hour))
	write("Projets/Site vitrine/dist/index.html", now)

	if got := resolvePreviewEntry(wd); got != "Projets/Site vitrine/dist/index.html" {
		t.Fatalf("a site filed two levels down is found, the latest first: %q", got)
	}
	if got := resolvePreviewEntryAt(wd, "Projets/Ancien site"); got != "Projets/Ancien site/index.html" {
		t.Fatalf("a chosen folder shows that site: %q", got)
	}
	if got := resolvePreviewEntryAt(wd, "../etc"); got != "" {
		t.Fatalf("a folder outside the workspace shows nothing: %q", got)
	}
	if got := resolvePreviewEntryAt(wd, "Notes"); got != "" {
		t.Fatalf("a folder without a site shows nothing: %q", got)
	}
	if got := escapePreviewPath("Projets/Site vitrine/index.html"); got != "Projets/Site%20vitrine/index.html" {
		t.Fatalf("preview urls escape each segment: %q", got)
	}
}
