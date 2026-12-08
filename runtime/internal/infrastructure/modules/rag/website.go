package rag

import (
	"context"
	"fmt"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/indexer"
)

// WebCrawlOpts tunes a one-shot website crawl. Zero values fall back to the
// crawler's own defaults (sitemap-aware, same-domain, robots-respecting).
type WebCrawlOpts struct {
	MaxPages      int
	MaxDepth      int
	SameDomain    *bool
	Sitemap       *bool
	RespectRobots *bool
	Files         bool              // also index linked PDF/DOCX/text files
	Headers       map[string]string // auth headers (Cookie / Authorization / …) for a private site
	RenderJS      bool              // render pages in a real browser (SPA sites)
	AllowPrivate  *bool             // allow private/loopback hosts (tests / internal)
}

// WebPage is one crawled+ingested page: its URL and the number of chunks it
// produced — kept so the page's chunks can be deleted later (one source per
// page).
type WebPage struct {
	URL    string `json:"url"`
	Chunks int    `json:"chunks"`
}

// WebIngestResult is the outcome of a website crawl+ingest. TruncReason is set
// when the crawl did NOT cover the whole site: "bytes" (the caller's storage
// quota ran out) or "pages" (the per-crawl page cap was hit). Empty = the whole
// site was crawled. The caller turns this into a user-facing note.
type WebIngestResult struct {
	Pages       []WebPage `json:"pages"`
	Bytes       int64     `json:"bytes"`
	Truncated   bool      `json:"truncated"`    // any truncation (kept for compat)
	TruncReason string    `json:"trunc_reason"` // "" | "bytes" | "pages"
}

// errQuotaReached stops the crawl cleanly once the byte budget is exhausted.
var errQuotaReached = fmt.Errorf("rag: website quota reached")

// IngestWebsite crawls rawURL and ingests each page into kb exactly like a file
// document, but one source per page (source = page URL, so a hit cites the real
// page). Same scoped namespace as everything else in the KB, so a website
// inherits the KB's tenant isolation. maxBytes (>0) caps how many bytes of page
// text may be indexed: when reached the crawl stops and Truncated is set, so a
// user never silently exceeds their plan. Heavy (network + embeddings) — runs in
// the worker, never on the agent loop.
// pageIDKey makes a page's chunk-id key unique to its document, so the same URL
// added twice (two documents) never shares vectors. The citation stays the URL.
func pageIDKey(docID, pageURL string) string { return docID + "\x00" + pageURL }

func (ing *Ingestor) IngestWebsite(ctx context.Context, kb, docID, rawURL string, o WebCrawlOpts, maxBytes int64) (WebIngestResult, error) {
	if o.RenderJS {
		return ing.ingestWebsiteJS(ctx, kb, docID, rawURL, o, maxBytes)
	}
	opts := map[string]any{"url": rawURL}
	if o.MaxPages > 0 {
		opts["max_pages"] = o.MaxPages
	}
	if o.MaxDepth > 0 {
		opts["max_depth"] = o.MaxDepth
	}
	if o.SameDomain != nil {
		opts["same_domain"] = *o.SameDomain
	}
	if o.Sitemap != nil {
		opts["sitemap"] = *o.Sitemap
	}
	if o.RespectRobots != nil {
		opts["respect_robots"] = *o.RespectRobots
	}
	if o.Files {
		opts["files"] = true
	}
	if len(o.Headers) > 0 {
		hs := make(map[string]any, len(o.Headers))
		for k, v := range o.Headers {
			hs[k] = v
		}
		opts["headers"] = hs
	}
	spec := indexer.SourceSpec{Name: rawURL, Type: "web", KB: kb, Opts: opts}
	var res WebIngestResult
	err := indexer.Walk(ctx, spec, func(d indexer.Document) error {
		// A crawled page is HTML text; a linked file arrives as bytes to extract.
		text := d.Text
		if text == "" && len(d.Bytes) > 0 {
			ext, _ := d.Meta["ext"].(string)
			loaded, lerr := LoadBytes(ext, d.Bytes)
			if lerr != nil {
				return nil // skip an unreadable file, keep crawling
			}
			text = loaded.Text
		}
		if strings.TrimSpace(text) == "" {
			return nil
		}
		if maxBytes > 0 && res.Bytes+int64(len(text)) > maxBytes {
			res.Truncated = true
			res.TruncReason = "bytes"
			return errQuotaReached
		}
		n, e := ing.IngestAs(ctx, kb, pageIDKey(docID, d.ID), d.ID, text)
		if e != nil {
			return e
		}
		if n > 0 {
			res.Pages = append(res.Pages, WebPage{URL: d.ID, Chunks: n})
			res.Bytes += int64(len(text))
		}
		return nil
	})
	if err == errQuotaReached {
		err = nil
	}
	// Hitting the page cap means the site may have more pages we didn't reach.
	if res.TruncReason == "" && o.MaxPages > 0 && len(res.Pages) >= o.MaxPages {
		res.Truncated = true
		res.TruncReason = "pages"
	}
	return res, err
}

// DeleteWebsite removes every chunk a crawled website produced (keyed by the
// document id so it never touches another document that shares a page URL).
func (ing *Ingestor) DeleteWebsite(ctx context.Context, kb, docID string, pages []WebPage) error {
	for _, p := range pages {
		if p.Chunks <= 0 {
			continue
		}
		if err := ing.DeleteDoc(ctx, kb, pageIDKey(docID, p.URL), p.Chunks); err != nil {
			return err
		}
	}
	return nil
}
