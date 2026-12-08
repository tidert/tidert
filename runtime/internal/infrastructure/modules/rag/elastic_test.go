package rag

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestEsIndex(t *testing.T) {
	cases := map[string]string{
		"docs":         "kb_docs_",
		"My KB!":       "kb_my_kb__",
		"Tickets-2024": "kb_tickets-2024_",
	}
	for in, wantPrefix := range cases {
		got := esIndex(in)
		if !strings.HasPrefix(got, wantPrefix) {
			t.Errorf("esIndex(%q) = %q, want prefix %q", in, got, wantPrefix)
		}
	}
}

// Distinct kb names that sanitize to the same string must never collide —
// see pgTable's identical guarantee and TestProbe_KBNameCollisionPgvector.
func TestEsIndex_DistinctNamesNeverCollide(t *testing.T) {
	a, b := esIndex("My-KB"), esIndex("my_kb")
	if a == b {
		t.Fatalf("esIndex(%q) == esIndex(%q) == %q, must be distinct", "My-KB", "my_kb", a)
	}
}

func TestEsFilters(t *testing.T) {
	if got := esFilters(Filter{}); got != nil {
		t.Errorf("empty filter → %v, want nil", got)
	}
	got := esFilters(Filter{Must: map[string][]string{"owner": {"alice", "bob"}}})
	want := []map[string]any{{"terms": map[string]any{"meta.owner": []string{"alice", "bob"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("esFilters = %v, want %v", got, want)
	}
}

func TestParseHits(t *testing.T) {
	body := []byte(`{"hits":{"hits":[
		{"_id":"a","_score":1.9,"_source":{"text":"alpha","source":"s1","chunk":0,"meta":{"owner":"alice"}}},
		{"_id":"b","_score":1.2,"_source":{"text":"beta","source":"s2","chunk":3}}
	]}}`)
	hits, err := parseHits(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].ID != "a" || hits[0].Score != 1.9 || hits[0].Source != "s1" {
		t.Fatalf("parseHits = %+v", hits)
	}
	if hits[1].Chunk != 3 {
		t.Errorf("chunk parse: %+v", hits[1])
	}
}

func TestElasticBackend_Live(t *testing.T) {
	url := os.Getenv("ES_URL")
	if url == "" {
		url = "http://localhost:9200"
	}
	be, err := newElasticBackend(Backend{Type: "elasticsearch", URL: url})
	if err != nil {
		t.Fatal(err)
	}
	defer be.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := be.ListKBs(ctx); err != nil {
		t.Skipf("no Elasticsearch at %s: %v", url, err)
	}

	const kb = "estest"
	_ = be.DeleteKB(ctx, kb)
	if err := be.EnsureKB(ctx, kb, 4); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	docs := []Document{
		{ID: "a", Vector: []float32{1, 0, 0, 0}, Text: "alpha apple", Source: "s1", Chunk: 0, Meta: map[string]any{"owner": "alice"}},
		{ID: "b", Vector: []float32{0, 1, 0, 0}, Text: "beta banana", Source: "s2", Chunk: 0, Meta: map[string]any{"owner": "bob"}},
		{ID: "c", Vector: []float32{0, 0, 1, 0}, Text: "gamma grape", Source: "s1", Chunk: 1, Meta: map[string]any{"owner": "alice"}},
	}
	if err := be.Upsert(ctx, kb, docs); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if n, _ := be.CountKB(ctx, kb); n != 3 {
		t.Fatalf("count = %d, want 3", n)
	}

	hits, err := be.Search(ctx, kb, []float32{0.9, 0.1, 0, 0}, 2, Filter{})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) == 0 || hits[0].ID != "a" {
		t.Fatalf("top hit = %+v, want a", hits)
	}

	hits, err = be.Search(ctx, kb, []float32{0.9, 0.1, 0, 0}, 3, Filter{Must: map[string][]string{"owner": {"bob"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ID != "b" {
		t.Fatalf("ACL filter failed: %+v, want only b", hits)
	}

	if all, _ := be.Scan(ctx, kb); len(all) != 3 {
		t.Fatalf("scan = %d, want 3", len(all))
	}

	if err := be.DeleteBySource(ctx, kb, "s1"); err != nil {
		t.Fatalf("delete_by_source: %v", err)
	}
	if n, _ := be.CountKB(ctx, kb); n != 1 {
		t.Fatalf("after delete count = %d, want 1", n)
	}
	_ = be.DeleteKB(ctx, kb)
}
