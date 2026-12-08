package rag

import (
	"context"
	"testing"

	pkgmodule "github.com/fluxrt/fluxrt/runtime/pkg/module"
)

func TestProbe_ACL_IndexerContext_DocsInvisible(t *testing.T) {
	cfg, _ := ParseConfig(map[string]any{"acl": map[string]any{"enabled": true}})
	eng := NewEngine(cfg, newFakeBackend(), fakeEmbedder{dim: 64}, nil)

	bg := context.Background()
	if _, err := eng.IngestWithMeta(bg, "kb", "indexed source document about deploy application production server", "source.md", map[string]any{"url": "https://x"}); err != nil {
		t.Fatalf("indexer-style ingest: %v", err)
	}

	alice := pkgmodule.WithUserID(context.Background(), "alice")
	hits, err := eng.Query(alice, "kb", "deploy application server", 10)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	t.Logf("ACL+indexer: alice sees %d hits for an indexer-ingested doc", len(hits))
	if len(hits) == 0 {
		t.Fatalf(">>> ACL+SOURCES GAP: trigger-indexed docs (owner-less background ctx) must be tagged shared and visible to every user once ACL is on.")
	}

	bob := pkgmodule.WithUserID(context.Background(), "bob")
	bHits, err := eng.Query(bob, "kb", "deploy application server", 10)
	if err != nil {
		t.Fatalf("bob query: %v", err)
	}
	if len(bHits) == 0 {
		t.Fatalf(">>> a shared/background-ingested doc must be visible to every user of the app, not just the first one who queried it.")
	}
}
