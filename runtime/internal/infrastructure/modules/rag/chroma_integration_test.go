package rag

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	pkgmodule "github.com/tidert/tidert/runtime/pkg/module"
)

func TestChroma_Integration(t *testing.T) {
	address := os.Getenv("CHROMA_URL")
	if address == "" {
		t.Skip("set CHROMA_URL (e.g. http://localhost:8000) to run against Chroma 1.5.9")
	}
	be, err := newBackend(Config{Backend: Backend{Type: "chroma", URL: address}})
	if err != nil {
		t.Fatal(err)
	}
	defer be.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	kb := "tide_rag_itest_" + uuid.NewString()
	t.Cleanup(func() { _ = be.DeleteKB(context.Background(), kb) })
	if err = be.EnsureKB(ctx, kb, 4); err != nil {
		t.Fatal(err)
	}
	if err = be.EnsureKB(ctx, kb, 4); err != nil {
		t.Fatalf("ensure idempotent: %v", err)
	}
	info, err := be.KBInfo(ctx, kb)
	if err != nil || info != (KBStats{Exists: true, Dim: 4}) {
		t.Fatalf("empty KB info=%+v, err=%v", info, err)
	}
	if err = be.EnsureKB(ctx, kb, 3); err == nil {
		t.Fatal("dimension mismatch accepted")
	}
	docs := []Document{
		{ID: "a", Vector: []float32{1, 0, 0, 0}, Text: "alpha apple", Source: "s", Chunk: 0, Meta: map[string]any{"owner": "alice", "tags": []string{"x", "y"}}},
		{ID: "b", Vector: []float32{0, 1, 0, 0}, Text: "beta banana", Source: "s", Chunk: 1, Meta: map[string]any{"owner": "bob"}},
		{ID: "c", Vector: []float32{0, 0, 1, 0}, Text: "gamma grape", Source: "other", Chunk: 0, Meta: map[string]any{"owner": "__shared__", "tags": []string{"y"}}},
	}
	for i := 0; i < 2; i++ {
		if err = be.Upsert(ctx, kb, docs); err != nil {
			t.Fatalf("upsert %d: %v", i, err)
		}
	}
	if n, err := be.CountKB(ctx, kb); err != nil || n != 3 {
		t.Fatalf("count %d, err %v", n, err)
	}
	query := []float32{1, 0, 0, 0}
	hits, err := be.Search(ctx, kb, query, 3, Filter{})
	if err != nil || len(hits) != 3 || hits[0].ID != "a" || hits[0].Source != "s" || hits[0].Chunk != 0 || hits[0].Text != "alpha apple" || hits[0].Score < 0.99 || math.Abs(float64(hits[1].Score)) > 0.001 {
		t.Fatalf("ranked citation %+v, err=%v", hits, err)
	}
	checks := []struct {
		name   string
		filter Filter
		want   []string
	}{
		{"exclude nearer private document", Filter{Must: map[string][]string{"owner": {"bob"}}}, []string{"b"}},
		{"array and scalar filters", Filter{Must: map[string][]string{"owner": {"alice", "__shared__"}, "tags": {"y"}}}, []string{"a", "c"}},
		{"no matching owner", Filter{Must: map[string][]string{"owner": {"unknown"}}}, nil},
		{"empty allowed set fails closed", Filter{Must: map[string][]string{"owner": {}}}, nil},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			got, err := be.Search(ctx, kb, query, 3, check.filter)
			if err != nil || len(got) != len(check.want) {
				t.Fatalf("hits=%+v, err=%v, want=%v", got, err, check.want)
			}
			for i, id := range check.want {
				if got[i].ID != id {
					t.Fatalf("got=%+v, want=%v", got, check.want)
				}
			}
		})
	}
	docs[0].Meta = map[string]any{"owner": "bob"}
	if err = be.Upsert(ctx, kb, docs[:1]); err != nil {
		t.Fatal(err)
	}
	hits, err = be.Search(ctx, kb, query, 3, Filter{Must: map[string][]string{"owner": {"alice"}}})
	if err != nil || len(hits) != 0 {
		t.Fatalf("stale ACL survived: %+v, %v", hits, err)
	}
	hits, err = be.Search(ctx, kb, query, 3, Filter{Must: map[string][]string{"tags": {"y"}}})
	if err != nil || len(hits) != 1 || hits[0].ID != "c" {
		t.Fatalf("stale array membership: %+v, %v", hits, err)
	}
	scanned, err := be.Scan(ctx, kb)
	if err != nil || len(scanned) != 3 {
		t.Fatalf("scan %+v, %v", scanned, err)
	}
	if err = be.DeleteByIDs(ctx, kb, []string{"b"}); err != nil {
		t.Fatal(err)
	}
	if err = be.DeleteBySource(ctx, kb, "s"); err != nil {
		t.Fatal(err)
	}
	if n, err := be.CountKB(ctx, kb); err != nil || n != 1 {
		t.Fatalf("after delete count=%d err=%v", n, err)
	}
	// Multiple pages prove scans cannot silently truncate at the API page limit.
	many := make([]Document, chromaPageSize+1)
	for i := range many {
		many[i] = Document{ID: fmt.Sprintf("page-%d", i), Vector: query, Text: "page", Source: "bulk", Chunk: i}
	}
	if err = be.Upsert(ctx, kb, many); err != nil {
		t.Fatal(err)
	}
	scanned, err = be.Scan(ctx, kb)
	if err != nil || len(scanned) != len(many)+1 {
		t.Fatalf("paged scan count=%d err=%v", len(scanned), err)
	}
	names, err := be.ListKBs(ctx)
	if err != nil || !contains(names, kb) {
		t.Fatalf("list=%v err=%v", names, err)
	}
	if err = be.DeleteKB(ctx, kb); err != nil {
		t.Fatal(err)
	}
	info, err = be.KBInfo(ctx, kb)
	if err != nil || info.Exists {
		t.Fatalf("deleted KB info=%+v err=%v", info, err)
	}
}

func TestChroma_EngineIntegration(t *testing.T) {
	address := os.Getenv("CHROMA_URL")
	if address == "" {
		t.Skip("set CHROMA_URL")
	}
	cfg, err := ParseConfig(map[string]any{"backend": map[string]any{"type": "chroma", "url": address}, "pipeline": map[string]any{"retrieval": "hybrid"}})
	if err != nil {
		t.Fatal(err)
	}
	be, err := newBackend(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scoped := newNamespacedBackend(be, "chroma-integration-"+uuid.NewString())
	kb := "docs"
	t.Cleanup(func() { _ = scoped.DeleteKB(context.Background(), kb) })
	engine := NewEngine(cfg, scoped, fakeEmbedder{dim: 64}, nil)
	defer engine.Close()
	for i := 0; i < 2; i++ {
		if _, err = engine.Ingest(ctx, kb, "apples orchard apples", "orchard.md"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = engine.Ingest(ctx, kb, "bananas tropical fruit", "tropical.md"); err != nil {
		t.Fatal(err)
	}
	if n, err := scoped.CountKB(ctx, kb); err != nil || n != 2 {
		t.Fatalf("count %d err=%v", n, err)
	}
	// Recreate the engine to force the hybrid keyword index to load from Chroma.
	engine = NewEngine(cfg, scoped, fakeEmbedder{dim: 64}, nil)
	hits, err := engine.Query(ctx, kb, "apples orchard", 2)
	if err != nil || len(hits) == 0 || hits[0].Source != "orchard.md" {
		t.Fatalf("query hits=%+v err=%v", hits, err)
	}
}

func TestChroma_ModuleIntegration(t *testing.T) {
	address := os.Getenv("CHROMA_URL")
	if address == "" {
		t.Skip("set CHROMA_URL")
	}
	m := New()
	defer m.Stop(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	config := map[string]any{"backend": map[string]any{"type": "chroma", "url": address}, "citations": map[string]any{"enabled": true, "format": "inline"}}
	ctx = pkgmodule.WithAppID(ctx, "chroma-module-"+uuid.NewString())
	ctx = pkgmodule.WithEmbedder(ctx, fakeEmbedder{dim: 64})
	ctx = pkgmodule.WithModuleConfig(ctx, config)
	defer m.deleteKB(ctx, json.RawMessage(`{"name":"docs"}`))
	for _, payload := range []string{`{"knowledge_base":"docs","source":"refunds.md","text":"Refund requests accepted within thirty days"}`, `{"knowledge_base":"docs","source":"shipping.md","text":"Delivery takes two days"}`} {
		result, err := m.ingest(ctx, json.RawMessage(payload))
		if err != nil || !result.Success {
			t.Fatalf("module ingest failed: %+v %v", result, err)
		}
	}
	result, err := m.query(ctx, json.RawMessage(`{"knowledge_base":"docs","query":"refund requests accepted","top_k":1}`))
	if err != nil || !result.Success {
		t.Fatalf("module query failed: %+v %v", result, err)
	}
	data, ok := result.Data.(map[string]any)
	if !ok {
		t.Fatalf("unexpected data: %+v", result.Data)
	}
	hits, ok := data["results"].([]map[string]any)
	if !ok || len(hits) != 1 || hits[0]["source"] != "refunds.md" {
		t.Fatalf("unexpected citations: %+v", data)
	}
	if cite, _ := data["citations"].(string); cite == "" {
		t.Fatal("no citations rendered")
	}
	other := pkgmodule.WithAppID(ctx, "chroma-other-"+uuid.NewString())
	result, err = m.query(other, json.RawMessage(`{"knowledge_base":"docs","query":"refund requests accepted","top_k":1}`))
	if err == nil && result.Success {
		t.Fatalf("different app retrieved foreign KB: %+v", result)
	}
}
