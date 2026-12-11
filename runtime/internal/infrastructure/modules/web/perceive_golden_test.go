package web

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/tidert/tidert/runtime/internal/infrastructure/pageview"
)

var update = flag.Bool("update", false, "rewrite the golden files from the current behaviour")

// These are characterisation tests, and the distinction matters.
//
// They do not say what perception SHOULD do. They record what it does today,
// down to its quirks, so that a change to this code has to be deliberate: any
// difference shows up as a diff a human reads and either accepts as an
// improvement or rejects as a regression.
//
// They exist because `buildPageModel` and everything under it had no test at
// all — the exact code that is about to move into a shared package. Rewriting
// it with no record of the current output would be replacing something that
// works with something that compiles.
//
// Regenerate deliberately, never to make a failure go away:
//
//	go test ./internal/infrastructure/modules/web/ -run Golden -update
func TestPageModelGolden(t *testing.T) {
	pages, err := filepath.Glob("testdata/pages/*.html")
	if err != nil || len(pages) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, page := range pages {
		name := strings.TrimSuffix(filepath.Base(page), ".html")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			root, err := html.Parse(strings.NewReader(string(raw)))
			if err != nil {
				t.Fatal(err)
			}
			// Exactly what the tool hands an agent, through the same call
			// fetch.go makes — a golden that characterises an intermediate
			// value can pass while the output is broken.
			pv := pageview.FromHTML(root, "https://site.example/a/b").Fit(pageview.DefaultBudget)
			got := []byte(pv.Compact())

			golden := filepath.Join("testdata", "pagemodel", name+".txt")
			if *update {
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
				t.Logf("wrote %s (%d bytes)", golden, len(got))
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("no golden for %s — run with -update once, then read the diff before committing it", name)
			}
			if string(got) != string(want) {
				t.Errorf("the page model changed for %s.\n%s", name, firstDifference(string(want), string(got)))
			}
		})
	}
}

// firstDifference points at the line that moved instead of dumping two files
// and leaving the reader to find it.
func firstDifference(want, got string) string {
	w := strings.Split(want, "\n")
	g := strings.Split(got, "\n")
	for i := 0; i < len(w) || i < len(g); i++ {
		var lw, lg string
		if i < len(w) {
			lw = w[i]
		}
		if i < len(g) {
			lg = g[i]
		}
		if lw != lg {
			return "line " + strconv.Itoa(i+1) + ":\n  was: " + lw + "\n  now: " + lg
		}
	}
	return "(identical line by line, so the difference is trailing whitespace)"
}

// TestPageModelStaysBounded is not characterisation: it is the property that
// must hold whatever the implementation. A model that grows with the page
// instead of with what is on it is how a context gets eaten.
func TestPageModelStaysBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("<html><body><main>")
	for i := 0; i < 5000; i++ {
		b.WriteString(`<a href="/l`)
		b.WriteString(strconv.Itoa(i))
		b.WriteString(`">Link number `)
		b.WriteString(strconv.Itoa(i))
		b.WriteString(`</a><button>Button `)
		b.WriteString(strconv.Itoa(i))
		b.WriteString(`</button>`)
	}
	b.WriteString("</main></body></html>")

	root, err := html.Parse(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	out := pageview.FromHTML(root, "https://site.example/").Fit(pageview.DefaultBudget).Compact()
	if len(out) > 2*pageview.DefaultBudget {
		t.Errorf("model = %d bytes for a page of 5000 controls, budget %d",
			len(out), pageview.DefaultBudget)
	}
	if !strings.Contains(out, "hidden by the budget") {
		t.Error("the page was truncated without saying so")
	}
}

// TestPageModelNeverPanics guards the one thing worse than a wrong model: a
// daemon that dies on a page. The input comes from the open web.
func TestPageModelNeverPanics(t *testing.T) {
	for _, in := range []string{
		"", "<", "<html", "<a href=", "<<<>>>",
		"<html><body><a href='/x'>" + strings.Repeat("<div>", 500),
		"<table><tr><td><table><tr><td>" + strings.Repeat("<b>x</b>", 1000),
	} {
		root, err := html.Parse(strings.NewReader(in))
		if err != nil {
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic on %q: %v", trim(in, 40), r)
				}
			}()
			pageview.FromHTML(root, "https://site.example/").Fit(0).Compact()
		}()
	}
}

func trim(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
