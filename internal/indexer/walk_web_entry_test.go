package indexer

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Proves the one-shot Walk entry point (used to crawl a website into a KB)
// drives the registered web connector: it fetches pages, follows same-domain
// links, and emits each page's text as a Document.
func TestWalkWebEntryEmitsPages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><title>Home</title></head><body><h1>Welcome</h1><p>The launch code name is Falcon.</p><a href="/about">about</a></body></html>`)
	})
	mux.HandleFunc("/about", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><p>We are a small team building agents.</p></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	got := map[string]string{}
	err := Walk(context.Background(), SourceSpec{
		Type: "web",
		Opts: map[string]any{
			"url":            srv.URL,
			"same_domain":    true,
			"allow_private":  true, // httptest listens on 127.0.0.1
			"respect_robots": false,
			"max_pages":      10,
		},
	}, func(d Document) error {
		got[d.ID] = d.Text
		return nil
	})
	if err != nil {
		t.Fatalf("Walk web: %v", err)
	}
	if len(got) < 2 {
		t.Fatalf("expected the crawl to follow the link and emit >=2 pages, got %d: %v", len(got), docKeysOf(got))
	}
	var joined string
	for _, txt := range got {
		joined += txt + "\n"
	}
	if !strings.Contains(joined, "Falcon") {
		t.Fatalf("crawled text should carry the home page content, got: %q", joined)
	}
}

// Proves the crawler indexes a linked file (e.g. a .txt/.csv/.pdf) as raw bytes
// (Meta ext/kind) when files:true — the caller extracts text from those bytes.
func TestWalkWebLinkedFiles(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><a href="/report.csv">report</a></body></html>`)
	})
	mux.HandleFunc("/report.csv", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		fmt.Fprint(w, "name,code\nlaunch,Falcon\n")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var fileDoc *Document
	err := Walk(context.Background(), SourceSpec{
		Type: "web",
		Opts: map[string]any{
			"url": srv.URL, "same_domain": true, "allow_private": true,
			"respect_robots": false, "files": true, "max_pages": 10,
		},
	}, func(d Document) error {
		if d.Meta != nil && d.Meta["kind"] == "file" {
			cp := d
			fileDoc = &cp
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if fileDoc == nil {
		t.Fatal("expected a linked file to be emitted as a file document")
	}
	if fileDoc.Meta["ext"] != ".csv" || len(fileDoc.Bytes) == 0 {
		t.Fatalf("file doc should carry .csv bytes, got ext=%v bytes=%d", fileDoc.Meta["ext"], len(fileDoc.Bytes))
	}
	if !strings.Contains(string(fileDoc.Bytes), "Falcon") {
		t.Fatalf("file bytes should hold the csv content, got %q", string(fileDoc.Bytes))
	}
}

func docKeysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
