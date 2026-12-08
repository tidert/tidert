//go:build onnx

package rag

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/embeddings"
	pkgmodule "github.com/fluxrt/fluxrt/runtime/pkg/module"
)

func TestProbe_CrossAppSharedKB(t *testing.T) {
	qurl := os.Getenv("QDRANT_URL")
	if qurl == "" {
		qurl = "localhost:6334"
	}
	mgr := embeddings.NewManager("", embeddings.ModeONNX, false, nil)
	defer mgr.Close()

	// mkEngine mirrors Module.engineFor: every app gets its VectorBackend
	// wrapped by newNamespacedBackend(be, appID), scoping every kb name to
	// that app. Without that wrapper this test reproduces the leak (verified
	// live against a real Qdrant before this fix landed).
	mkEngine := func(appID string) *Engine {
		cfg, _ := ParseConfig(map[string]any{
			"embedding_model": "minilm-l12",
			"backend":         map[string]any{"type": "qdrant", "url": qurl},
			"pipeline":        map[string]any{"retrieval": "semantic"},
		})
		be, err := newBackend(cfg)
		if err != nil {
			t.Fatalf("backend: %v", err)
		}
		be = newNamespacedBackend(be, appID)
		return NewEngine(cfg, be, onnxEmbedder{mgr: mgr}, nil)
	}

	const kb = "shared_default"
	engA := mkEngine("appA")
	engB := mkEngine("appB")
	defer engA.Close()
	defer engB.Close()
	_ = engA.backend.DeleteKB(context.Background(), kb)
	_ = engB.backend.DeleteKB(context.Background(), kb)

	ctxA := pkgmodule.WithAppID(context.Background(), "appA")
	if _, err := engA.Ingest(ctxA, kb, "APPA-SECRET: internal revenue projections Q4 confidential", "secret"); err != nil {
		t.Fatalf("appA ingest: %v", err)
	}

	// appB must have its own kb populated too — both apps use the same kb
	// *name* ("default"-style), which is the realistic scenario this test
	// guards against. Querying a kb appB never ingested into is a separate
	// (pre-existing, unrelated) robustness question, not what's under test.
	ctxB := pkgmodule.WithAppID(context.Background(), "appB")
	if _, err := engB.Ingest(ctxB, kb, "APPB-OWN-DOC: unrelated onboarding notes", "own"); err != nil {
		t.Fatalf("appB ingest: %v", err)
	}
	hits, err := engB.Query(ctxB, kb, "revenue projections confidential", 3)
	if err != nil {
		t.Fatalf("appB query: %v", err)
	}
	leaked := false
	for _, h := range hits {
		if strings.Contains(h.Text, "APPA-SECRET") {
			leaked = true
		}
	}
	t.Logf("appB sees %d hits on shared KB; appA-secret leaked to appB = %v", len(hits), leaked)
	if leaked {
		t.Fatalf(">>> CROSS-APP DATA MIXING: app B read app A's docs from shared backend+KB. Isolation is not app-scoped at storage.")
	}
	_ = engA.backend.DeleteKB(context.Background(), kb)
	_ = engB.backend.DeleteKB(context.Background(), kb)
}

func TestProbe_KBNameCollisionPgvector(t *testing.T) {
	dsn := os.Getenv("PGVECTOR_DSN")
	if dsn == "" {
		dsn = "postgres://postgres:postgres@localhost:5433/postgres?sslmode=disable"
	}
	mgr := embeddings.NewManager("", embeddings.ModeONNX, false, nil)
	defer mgr.Close()
	cfg, _ := ParseConfig(map[string]any{
		"embedding_model": "minilm-l12",
		"backend":         map[string]any{"type": "pgvector", "dsn": dsn},
		"pipeline":        map[string]any{"retrieval": "semantic"},
	})
	be, err := newBackend(cfg)
	if err != nil {
		t.Skipf("pgvector backend: %v", err)
	}
	defer be.Close()
	eng := NewEngine(cfg, be, onnxEmbedder{mgr: mgr}, nil)

	t.Logf("pgTable('My-KB')=%q  pgTable('my_kb')=%q  pgTable('my.kb')=%q",
		pgTable("My-KB"), pgTable("my_kb"), pgTable("my.kb"))

	_ = be.DeleteKB(context.Background(), "My-KB")
	_ = be.DeleteKB(context.Background(), "my_kb")
	ctx := context.Background()
	if _, err := eng.Ingest(ctx, "My-KB", "DOC-IN-MYKB-HYPHEN: alpha bravo charlie", "h"); err != nil {
		t.Fatalf("ingest My-KB: %v", err)
	}
	// "my_kb" is a distinct kb that happens to sanitize to the same string as
	// "My-KB" — it must get its own table, populated with its own doc, so the
	// query below proves isolation rather than erroring on a missing table.
	if _, err := eng.Ingest(ctx, "my_kb", "DOC-IN-MY-KB-UNDERSCORE: delta echo foxtrot", "u"); err != nil {
		t.Fatalf("ingest my_kb: %v", err)
	}
	hits, err := eng.Query(ctx, "my_kb", "alpha bravo charlie", 3)
	if err != nil {
		t.Fatalf("query my_kb: %v", err)
	}
	mixed := false
	for _, h := range hits {
		if strings.Contains(h.Text, "DOC-IN-MYKB-HYPHEN") {
			mixed = true
		}
	}
	t.Logf("query 'my_kb' returned %d hits; doc in 'My-KB' visible = %v", len(hits), mixed)
	if mixed {
		t.Fatalf(">>> KB-NAME COLLISION: 'My-KB' and 'my_kb' share physical table %q / %q.", pgTable("My-KB"), pgTable("my_kb"))
	}
	_ = be.DeleteKB(context.Background(), "My-KB")
	_ = be.DeleteKB(context.Background(), "my_kb")
}
