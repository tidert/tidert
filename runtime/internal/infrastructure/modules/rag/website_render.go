package rag

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	htmltomd "github.com/JohannesKaufmann/html-to-markdown/v2"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/browserdrv"
)

var hrefRe = regexp.MustCompile(`(?i)<a\b[^>]*\bhref\s*=\s*["']([^"'#]+)["']`)

// ingestWebsiteJS crawls a site with a real browser (JS rendered) via a simple
// same-domain BFS. Used only when RenderJS is set — heavier than the plain HTTP
// crawl, so it stays opt-in. Runs in the worker; if no browser is available it
// returns an error so the caller marks the source failed with a clear message.
func (ing *Ingestor) ingestWebsiteJS(ctx context.Context, kb, docID, rawURL string, o WebCrawlOpts, maxBytes int64) (WebIngestResult, error) {
	seed, err := url.Parse(rawURL)
	if err != nil || (seed.Scheme != "http" && seed.Scheme != "https") {
		return WebIngestResult{}, fmt.Errorf("rag: invalid url")
	}
	maxPages := o.MaxPages
	if maxPages <= 0 {
		maxPages = 100
	}
	sameDomain := o.SameDomain == nil || *o.SameDomain
	domainOK := func(host string) error {
		if sameDomain && host != seed.Hostname() {
			return fmt.Errorf("off-domain")
		}
		return nil
	}

	eng := browserdrv.New("kb-crawl")
	defer eng.Close()

	visited := map[string]bool{}
	queue := []string{canonicalURL(seed)}
	var res WebIngestResult

	for len(queue) > 0 && len(res.Pages) < maxPages {
		u := queue[0]
		queue = queue[1:]
		if visited[u] {
			continue
		}
		visited[u] = true

		r, nerr := eng.Navigate(ctx, "kb-crawl", u, o.allowPrivate(), 30*time.Second, domainOK, false, false, false)
		if nerr != nil {
			if len(res.Pages) == 0 && len(visited) == 1 {
				// The very first navigation failed → surface it (e.g. no browser).
				return WebIngestResult{}, fmt.Errorf("rag: browser render: %w", nerr)
			}
			continue
		}
		md, cerr := htmltomd.ConvertString(r.HTML)
		if cerr == nil {
			text := strings.TrimSpace(md)
			if text != "" {
				if maxBytes > 0 && res.Bytes+int64(len(text)) > maxBytes {
					res.Truncated = true
					res.TruncReason = "bytes"
					return res, nil
				}
				n, ierr := ing.IngestAs(ctx, kb, pageIDKey(docID, u), u, text)
				if ierr != nil {
					return res, ierr
				}
				if n > 0 {
					res.Pages = append(res.Pages, WebPage{URL: u, Chunks: n})
					res.Bytes += int64(len(text))
				}
			}
		}

		base, _ := url.Parse(u)
		for _, m := range hrefRe.FindAllStringSubmatch(r.HTML, -1) {
			link, perr := base.Parse(m[1])
			if perr != nil || (link.Scheme != "http" && link.Scheme != "https") {
				continue
			}
			if sameDomain && link.Hostname() != seed.Hostname() {
				continue
			}
			cu := canonicalURL(link)
			if !visited[cu] {
				queue = append(queue, cu)
			}
		}
	}
	if res.TruncReason == "" && len(res.Pages) >= maxPages {
		res.Truncated = true
		res.TruncReason = "pages"
	}
	return res, nil
}

func canonicalURL(u *url.URL) string {
	c := *u
	c.Fragment = ""
	return c.String()
}

func (o WebCrawlOpts) allowPrivate() bool {
	return o.AllowPrivate != nil && *o.AllowPrivate
}
