package compiler

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/bundle"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

func TestMergeDocsFragment(t *testing.T) {
	root := t.TempDir()
	yaml := []byte(`docs:
  readme: docs/README.md
  pages:
    - id: getting-started
      title: Getting started
      path: docs/getting-started.md
    - id: tips
      title: Tips
      path: docs/tips.md
`)
	if err := os.WriteFile(filepath.Join(root, "docs.yaml"), yaml, 0o644); err != nil {
		t.Fatal(err)
	}

	def := &schema.AppDefinition{}
	mergeDocsFragment(&bundle.Bundle{Root: root}, def, diagnostic.NewBag(), nil)
	if def.Docs == nil {
		t.Fatal("expected docs block from docs.yaml")
	}
	if def.Docs.Readme != "docs/README.md" {
		t.Fatalf("readme=%q", def.Docs.Readme)
	}
	if len(def.Docs.Pages) != 2 {
		t.Fatalf("pages=%d", len(def.Docs.Pages))
	}
	if def.Docs.Pages[0].ID != "getting-started" {
		t.Fatalf("first page=%+v", def.Docs.Pages[0])
	}
}

func TestMergeDocsFragmentInlineWins(t *testing.T) {
	root := t.TempDir()
	yaml := []byte(`docs:
  pages:
    - id: getting-started
      title: From fragment
      path: docs/from-fragment.md
    - id: extra
      title: Extra
      path: docs/extra.md
`)
	if err := os.WriteFile(filepath.Join(root, "docs.yaml"), yaml, 0o644); err != nil {
		t.Fatal(err)
	}

	def := &schema.AppDefinition{
		Docs: &schema.DocsBlock{
			Readme: "docs/README.md",
			Pages: []schema.DocsPage{
				{ID: "getting-started", Title: "From app.yaml", Path: docsInlinePath()},
			},
		},
	}
	mergeDocsFragment(&bundle.Bundle{Root: root}, def, diagnostic.NewBag(), nil)
	if def.Docs.Readme != "docs/README.md" {
		t.Fatalf("inline readme must win: %q", def.Docs.Readme)
	}
	if len(def.Docs.Pages) != 2 {
		t.Fatalf("pages=%d want 2", len(def.Docs.Pages))
	}
	if def.Docs.Pages[0].Title != "From app.yaml" {
		t.Fatalf("inline page must win: %+v", def.Docs.Pages[0])
	}
	if def.Docs.Pages[1].ID != "extra" {
		t.Fatalf("fragment-only page missing: %+v", def.Docs.Pages)
	}
}

func docsInlinePath() string { return "docs/from-app.yaml.md" }

func TestMergeDocsFragmentAbsentIsNoop(t *testing.T) {
	def := &schema.AppDefinition{}
	mergeDocsFragment(&bundle.Bundle{Root: t.TempDir()}, def, diagnostic.NewBag(), nil)
	if def.Docs != nil {
		t.Fatalf("absent docs.yaml must leave Docs nil, got %+v", def.Docs)
	}
}
