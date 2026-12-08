package web

import (
	"context"
	"net/http"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"

	"net/url"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/pageview"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/browserdrv"
)

type crawlSpec struct {
	Depth      int   `json:"depth"`
	MaxPages   int   `json:"max_pages"`
	SameDomain *bool `json:"same_domain"`
}

const (
	crawlDefaultDepth = 2
	crawlMaxDepth     = 4
	crawlDefaultPages = 10
	crawlMaxPages     = 50
	crawlPageContent  = 1500
	crawlMaxLinks     = 40
)

func (m *Module) crawlSite(ctx context.Context, sessionKey, startURL string, spec crawlSpec, cfg Config, client *http.Client, rt time.Duration) tool.Result {
	depth := clampInt(spec.Depth, 1, crawlMaxDepth, crawlDefaultDepth)
	maxPages := clampInt(spec.MaxPages, 1, crawlMaxPages, crawlDefaultPages)
	sameDomain := spec.SameDomain == nil || *spec.SameDomain
	startHost := hostOf(startURL)

	crawlKey := sessionKey + "#crawl"

	type node struct {
		url   string
		depth int
	}
	queue := []node{{startURL, 1}}
	visited := map[string]bool{startURL: true}
	pages := make([]map[string]any, 0, maxPages)
	truncated := false

	for len(queue) > 0 {
		if len(pages) >= maxPages {
			truncated = true
			break
		}
		cur := queue[0]
		queue = queue[1:]

		if err := m.checkDomain(hostOf(cur.url)); err != nil {
			continue
		}
		html, finalURL, err := m.fetchPageHTML(ctx, crawlKey, cur.url, cfg, client, rt)
		if err != nil {
			continue
		}
		root := parseHTML(html)
		page := map[string]any{"url": finalURL, "depth": cur.depth}
		linkCount := 0
		if root != nil {
			if t := extractTitle(root); t != "" {
				page["title"] = t
			}
			page["content"] = truncateRunes(render(mainContent(root), false), crawlPageContent)
			pv := pageview.FromHTML(root, finalURL)
			links := make([]string, 0, len(pv.Nodes))
			for _, n := range pv.Nodes {
				if n.Role == pageview.RoleLink && n.URL != "" {
					links = append(links, absoluteURL(finalURL, n.URL))
				}
			}
			linkCount = len(links)
			if cur.depth < depth {
				for i, u := range links {
					if i >= crawlMaxLinks {
						break
					}
					if visited[u] || len(visited) > maxPages*8 {
						continue
					}
					if sameDomain && hostOf(u) != startHost {
						continue
					}
					visited[u] = true
					queue = append(queue, node{u, cur.depth + 1})
				}
			}
		}
		page["links"] = linkCount
		pages = append(pages, page)
	}

	if m.browser != nil {
		m.browser.CloseTab(ctx, crawlKey, false)
	}

	return tool.Result{
		Success: true,
		Data: map[string]any{
			"start":      startURL,
			"pages":      pages,
			"page_count": len(pages),
			"depth":      depth,
			"truncated":  truncated,
		},
		Display: &tool.DisplayHint{Type: "markdown", Title: "crawl " + startHost},
	}
}

func (m *Module) fetchPageHTML(ctx context.Context, tabKey, urlStr string, cfg Config, client *http.Client, rt time.Duration) (string, string, error) {
	doc, err := m.download(ctx, client, urlStr)
	if err != nil {
		return "", "", err
	}
	if doc.binaryNote != "" {
		return "", doc.finalURL, nil
	}
	html, finalURL := doc.body, doc.finalURL
	if m.browser != nil {
		visible := ""
		if probe := parseHTML(html); probe != nil {
			visible = render(probe, false)
		}
		if browserdrv.LooksLikeJSShell(html, visible) {
			if rr, rerr := m.browser.Navigate(ctx, tabKey, finalURL, cfg.AllowPrivateHosts, rt, m.checkDomain, false, false, false); rerr == nil && rr.HTML != "" {
				html = rr.HTML
				finalURL = firstNonEmpty(rr.FinalURL, finalURL)
			}
		}
	}
	return html, finalURL, nil
}

func clampInt(v, lo, hi, def int) int {
	if v <= 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// absoluteURL puts back the origin pageview strips.
//
// Relative links are what keeps a page model small — the origin repeated on
// every entry is pure repetition for a reader. A crawler, though, has to go
// and fetch them.
func absoluteURL(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}
