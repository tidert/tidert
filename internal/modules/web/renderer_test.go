package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A mock of Cloudflare Browser Rendering's /content endpoint, so the renderer
// logic (request shape, auth header, envelope parsing, error handling) is tested
// end-to-end without the network or a real token.
func mockCFServer(t *testing.T, handler func(reqBody map[string]any) (status int, respBody string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/content") {
			t.Errorf("expected path .../content, got %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("missing/wrong auth header: %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("wrong content-type: %q", got)
		}
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		status, resp := handler(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, resp)
	}))
}

func cfRenderer(endpoint string) *cloudflareRenderer {
	return &cloudflareRenderer{
		endpoint: strings.TrimRight(endpoint, "/"),
		token:    "test-token",
		client:   &http.Client{Timeout: 5 * time.Second},
		timeout:  5 * time.Second,
	}
}

func TestCloudflareRenderer_Success(t *testing.T) {
	var sawURL string
	srv := mockCFServer(t, func(body map[string]any) (int, string) {
		sawURL, _ = body["url"].(string)
		return 200, `{"success":true,"result":"<html><body><h1>Hello</h1></body></html>"}`
	})
	defer srv.Close()

	doc, err := cfRenderer(srv.URL).render(context.Background(), "https://example.com/page")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if sawURL != "https://example.com/page" {
		t.Fatalf("renderer sent wrong url: %q", sawURL)
	}
	if !strings.Contains(doc.body, "<h1>Hello</h1>") {
		t.Fatalf("body missing rendered html: %q", doc.body)
	}
	if doc.contentType != "text/html" {
		t.Fatalf("contentType = %q", doc.contentType)
	}
}

func TestCloudflareRenderer_APIError(t *testing.T) {
	srv := mockCFServer(t, func(map[string]any) (int, string) {
		return 200, `{"success":false,"errors":[{"code":1003,"message":"invalid url"}]}`
	})
	defer srv.Close()

	_, err := cfRenderer(srv.URL).render(context.Background(), "https://x.test")
	if err == nil || !strings.Contains(err.Error(), "invalid url") {
		t.Fatalf("expected API error surfaced, got %v", err)
	}
}

func TestCloudflareRenderer_EmptyResult(t *testing.T) {
	srv := mockCFServer(t, func(map[string]any) (int, string) {
		return 200, `{"success":true,"result":""}`
	})
	defer srv.Close()
	_, err := cfRenderer(srv.URL).render(context.Background(), "https://x.test")
	if err == nil {
		t.Fatal("expected error on empty result")
	}
}

func TestCloudflareRenderer_NonJSON(t *testing.T) {
	srv := mockCFServer(t, func(map[string]any) (int, string) {
		return 403, `Forbidden: token lacks Browser Rendering permission`
	})
	defer srv.Close()
	_, err := cfRenderer(srv.URL).render(context.Background(), "https://x.test")
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 surfaced, got %v", err)
	}
}

func TestBuildRenderer_Selection(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantNil bool
	}{
		{"direct backend → nil", Config{FetchBackend: "direct"}, true},
		{"empty backend → nil", Config{}, true},
		{"browser but no creds → nil", Config{FetchBackend: "browser"}, true},
		{"browser, account+token → renderer", Config{
			FetchBackend: "browser",
			APIKeys:      map[string]string{"render_account_id": "acct1", "render_token": "tok"},
		}, false},
		{"browser, endpoint override → renderer", Config{
			FetchBackend: "browser",
			APIKeys:      map[string]string{"render_endpoint": "https://x/y", "render_token": "tok"},
		}, false},
		{"browser, endpoint but no token → nil", Config{
			FetchBackend: "browser",
			APIKeys:      map[string]string{"render_endpoint": "https://x/y"},
		}, true},
		{"unknown provider → nil", Config{
			FetchBackend: "browser",
			APIKeys:      map[string]string{"render_provider": "acme", "render_token": "t", "render_account_id": "a"},
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := buildRenderer(tc.cfg, 10*time.Second)
			if tc.wantNil && r != nil {
				t.Fatalf("expected nil renderer, got %T", r)
			}
			if !tc.wantNil && r == nil {
				t.Fatal("expected a renderer, got nil")
			}
		})
	}
}

// The durable path: credentials given as ENV VAR NAMES, resolved from the
// process environment (which in prod comes from the systemd EnvironmentFile the
// worker inherits). This is what must keep working across restarts/redeploys.
func TestBuildRenderer_FromEnvVarNames(t *testing.T) {
	t.Setenv("TEST_CF_ACCT", "acct-from-env")
	t.Setenv("TEST_CF_TOKEN", "token-from-env")
	r := buildRenderer(Config{
		FetchBackend: "browser",
		APIKeys: map[string]string{
			"render_account_env": "TEST_CF_ACCT",
			"render_token_env":   "TEST_CF_TOKEN",
		},
	}, 10*time.Second)
	cf, ok := r.(*cloudflareRenderer)
	if !ok {
		t.Fatalf("expected renderer from env vars, got %T", r)
	}
	if !strings.Contains(cf.endpoint, "acct-from-env") {
		t.Fatalf("account not read from env: %q", cf.endpoint)
	}
	if cf.token != "token-from-env" {
		t.Fatalf("token not read from env: %q", cf.token)
	}
}

// Missing env var → no renderer (falls back to direct), never a broken renderer
// carrying an empty token. This is the "doesn't silently break" guarantee.
func TestBuildRenderer_MissingEnvStaysDirect(t *testing.T) {
	r := buildRenderer(Config{
		FetchBackend: "browser",
		APIKeys: map[string]string{
			"render_account_env": "DEFINITELY_UNSET_ACCT_VAR",
			"render_token_env":   "DEFINITELY_UNSET_TOKEN_VAR",
		},
	}, 10*time.Second)
	if r != nil {
		t.Fatalf("expected nil renderer when env vars are unset, got %T", r)
	}
}

func TestBuildRenderer_DefaultEndpointFromAccount(t *testing.T) {
	r := buildRenderer(Config{
		FetchBackend: "browser",
		APIKeys:      map[string]string{"render_account_id": "abc123", "render_token": "tok"},
	}, 10*time.Second)
	cf, ok := r.(*cloudflareRenderer)
	if !ok {
		t.Fatalf("wrong renderer type %T", r)
	}
	want := "https://api.cloudflare.com/client/v4/accounts/abc123/browser-rendering"
	if cf.endpoint != want {
		t.Fatalf("endpoint = %q, want %q", cf.endpoint, want)
	}
}

// loadDoc must PREFER the renderer, and fall back to the direct GET when the
// renderer fails — unless fallback is turned off.
func newModuleWithRenderer(t *testing.T, r pageRenderer, fallback string, pageServer string) *Module {
	t.Helper()
	m := &Module{}
	m.apply(Config{
		FetchBackend:      "browser",
		FetchFallback:     fallback,
		AllowPrivateHosts: true, // the fallback GET targets the httptest 127.0.0.1 server
		MaxContentLength:  1 << 20,
	})
	m.renderer = r // inject directly (buildRenderer needs real creds; we stub)
	_ = pageServer
	return m
}

type stubRenderer struct {
	html string
	err  error
}

func (s stubRenderer) name() string { return "stub" }
func (s stubRenderer) render(ctx context.Context, url string) (fetchedDoc, error) {
	if s.err != nil {
		return fetchedDoc{}, s.err
	}
	return fetchedDoc{body: s.html, finalURL: url, contentType: "text/html"}, nil
}

func TestLoadDoc_UsesRendererWhenItSucceeds(t *testing.T) {
	// A direct-GET server that would return DIFFERENT content, so we can prove
	// the renderer's output is the one used.
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>DIRECT</html>")
	}))
	defer page.Close()

	m := newModuleWithRenderer(t, stubRenderer{html: "<html>RENDERED</html>"}, "direct", page.URL)
	doc, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg)
	if err != nil {
		t.Fatalf("loadDoc: %v", err)
	}
	if !strings.Contains(doc.body, "RENDERED") {
		t.Fatalf("expected renderer output, got %q", doc.body)
	}
}

func TestLoadDoc_FallsBackToDirectOnRendererError(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>DIRECT-FALLBACK</html>")
	}))
	defer page.Close()

	m := newModuleWithRenderer(t, stubRenderer{err: context.DeadlineExceeded}, "direct", page.URL)
	doc, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg)
	if err != nil {
		t.Fatalf("loadDoc should have fallen back, got err: %v", err)
	}
	if !strings.Contains(doc.body, "DIRECT-FALLBACK") {
		t.Fatalf("expected direct fallback output, got %q", doc.body)
	}
}

func TestLoadDoc_NoFallbackSurfacesRendererError(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>DIRECT</html>")
	}))
	defer page.Close()

	m := newModuleWithRenderer(t, stubRenderer{err: context.DeadlineExceeded}, "none", page.URL)
	_, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg)
	if err == nil {
		t.Fatal("expected the renderer error to surface with fallback=none")
	}
}

func TestLoadDoc_NoRendererIsDirect(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>PLAIN</html>")
	}))
	defer page.Close()

	m := &Module{}
	m.apply(Config{AllowPrivateHosts: true, MaxContentLength: 1 << 20}) // direct backend
	if m.getRenderer() != nil {
		t.Fatal("expected no renderer on direct backend")
	}
	doc, err := m.loadDoc(context.Background(), m.client, page.URL, m.cfg)
	if err != nil {
		t.Fatalf("loadDoc: %v", err)
	}
	if !strings.Contains(doc.body, "PLAIN") {
		t.Fatalf("got %q", doc.body)
	}
}
