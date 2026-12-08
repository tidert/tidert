package web

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

// Live end-to-end test against the REAL Cloudflare Browser Rendering API,
// exercising the whole module path: config → buildRenderer → fetch() → loadDoc →
// cloudflareRenderer.render → real API → HTML extraction pipeline → result.
//
// Skipped unless creds are provided, so it is safe to commit and never runs in
// CI without a token:
//
//	FLUXRT_CF_ACCOUNT=<account-id> FLUXRT_CF_TOKEN=<api-token> \
//	  go test ./internal/infrastructure/modules/web/ -run TestLive_CloudflareFetch -v
func TestLive_CloudflareFetch(t *testing.T) {
	acct := os.Getenv("FLUXRT_CF_ACCOUNT")
	token := os.Getenv("FLUXRT_CF_TOKEN")
	if acct == "" || token == "" {
		t.Skip("set FLUXRT_CF_ACCOUNT and FLUXRT_CF_TOKEN to run the live Cloudflare renderer test")
	}

	m := &Module{}
	if err := m.Init(context.Background(), map[string]any{
		"fetch_backend": "browser",
		"api_keys": map[string]any{
			"render_provider":   "cloudflare",
			"render_account_id": acct,
			"render_token":      token,
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if m.getRenderer() == nil {
		t.Fatal("renderer not built from config")
	}

	// 1) direct renderer call returns real rendered HTML.
	doc, err := m.getRenderer().render(context.Background(), "https://example.com")
	if err != nil {
		t.Fatalf("live render: %v", err)
	}
	if !strings.Contains(doc.body, "Example Domain") {
		t.Fatalf("rendered HTML missing expected text; got %d bytes", len(doc.body))
	}
	t.Logf("rendered example.com: %d bytes of HTML via the real API", len(doc.body))

	// 2) full fetch() tool path, markdown extraction on top of the rendered HTML.
	raw, _ := json.Marshal(map[string]any{"url": "https://example.com", "format": "markdown"})
	res, err := m.fetch(context.Background(), raw)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if !res.Success {
		t.Fatalf("fetch not successful: %+v", res)
	}
	data, _ := res.Data.(map[string]any)
	content, _ := data["content"].(string)
	if !strings.Contains(content, "Example Domain") {
		t.Fatalf("extracted content missing expected text: %q", content)
	}
	if title, _ := data["title"].(string); title != "" {
		t.Logf("extracted title: %q", title)
	}
	t.Logf("fetch() via browser backend returned %d chars of markdown", len(content))
	_ = tool.Result{}
}

// Live test that the browser backend beats a plain GET on a JS-rendered page:
// httpbin/anything returns JSON, but a real target that needs JS is the point.
// Here we just prove the renderer path returns non-empty rendered HTML for a
// JS-driven page (React docs), which a naive scrape often gets as an empty shell.
func TestLive_CloudflareRendersJSPage(t *testing.T) {
	acct := os.Getenv("FLUXRT_CF_ACCOUNT")
	token := os.Getenv("FLUXRT_CF_TOKEN")
	if acct == "" || token == "" {
		t.Skip("set FLUXRT_CF_ACCOUNT and FLUXRT_CF_TOKEN to run the live Cloudflare renderer test")
	}
	m := &Module{}
	if err := m.Init(context.Background(), map[string]any{
		"fetch_backend": "browser",
		"api_keys": map[string]any{
			"render_account_id": acct, "render_token": token,
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	doc, err := m.getRenderer().render(context.Background(), "https://react.dev/")
	if err != nil {
		t.Fatalf("live render react.dev: %v", err)
	}
	if len(strings.TrimSpace(doc.body)) < 2000 {
		t.Fatalf("rendered react.dev suspiciously small (%d bytes) — JS may not have run", len(doc.body))
	}
	t.Logf("rendered react.dev (JS app): %d bytes", len(doc.body))
}
