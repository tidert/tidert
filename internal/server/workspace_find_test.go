package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindInWorkdir_MatchesNamesLikeAPersonTypesThem(t *testing.T) {
	wd := t.TempDir()
	for _, rel := range []string{"Clients/Devis Été 2026.pdf", "Clients/notes.md", "node_modules/devis.js", ".fluxrt/trash/x/devis.pdf", "Projets/Devis/brouillon.md"} {
		p := filepath.Join(wd, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	recordAuthors(wd, fileAuthor{Type: "agent", Handle: "nina"}, "Clients/Devis Été 2026.pdf")

	hits, _ := findInWorkdir(wd, "devis ete")
	if len(hits) != 1 || hits[0].Path != "Clients/Devis Été 2026.pdf" || hits[0].ModifiedBy == nil || hits[0].ModifiedBy.Handle != "nina" {
		t.Fatalf("accents and case do not matter, every word must match, and the author comes along: %+v", hits)
	}
	hits, _ = findInWorkdir(wd, "devis")
	var paths []string
	for _, h := range hits {
		paths = append(paths, h.Path)
	}
	if len(hits) != 2 || hits[0].Path != "Projets/Devis" {
		t.Fatalf("folders first, and internal or dependency folders are never searched: %v", paths)
	}
}
