package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/browserdrv"
)

const (
	defaultUserAgent  = "Mozilla/5.0 (compatible; AgentRuntime/1.0)"
	defaultMaxContent = 50000
	defaultCacheTTL   = 900 * time.Second
	defaultTimeout    = 30 * time.Second
	defaultCacheSize  = 100
	maxFetchBytes     = 12 << 20
)

type Config struct {
	SearchBackend  string `json:"search_backend" yaml:"search_backend"`
	SearchFallback string `json:"search_fallback" yaml:"search_fallback"`
	// FetchBackend selects HOW a page is loaded for `web.fetch`:
	//   "direct" (default) — a raw HTTP GET from this server.
	//   "browser" — a remote headless-browser renderer (real Chrome, runs off a
	//               provider's IPs), which loads and renders the page (JS run)
	//               and returns HTML. Far less likely to be blocked than a raw
	//               server-side GET. The provider is chosen by APIKeys below and
	//               is fully swappable (Cloudflare today, anything else tomorrow)
	//               without touching code — see renderer.go.
	FetchBackend string `json:"fetch_backend" yaml:"fetch_backend"`
	// FetchFallback: when FetchBackend="browser" and the renderer fails or is
	// unavailable, "direct" (default) falls back to the raw HTTP GET so a fetch
	// never hard-fails on a renderer outage. Set "" / "none" to surface the
	// renderer error instead.
	FetchFallback     string            `json:"fetch_fallback" yaml:"fetch_fallback"`
	UserAgent         string            `json:"user_agent" yaml:"user_agent"`
	CacheTTLSeconds   float64           `json:"cache_ttl" yaml:"cache_ttl"`
	MaxContentLength  int               `json:"max_content_length" yaml:"max_content_length"`
	FetchTimeoutSecs  float64           `json:"fetch_timeout" yaml:"fetch_timeout"`
	AllowedDomains    []string          `json:"allowed_domains" yaml:"allowed_domains"`
	BlockedDomains    []string          `json:"blocked_domains" yaml:"blocked_domains"`
	AllowPrivateHosts bool              `json:"allow_private_hosts" yaml:"allow_private_hosts"`
	DetectInjection   *bool             `json:"detect_injection" yaml:"detect_injection"`
	APIKeys           map[string]string `json:"api_keys" yaml:"api_keys"`
	// Submit lets the agent press a control that posts a form — an order, an
	// application, a message. Declared by the app, never by the agent.
	Submit bool `json:"submit" yaml:"submit"`
}

type Module struct {
	module.Base

	mu       sync.RWMutex
	cfg      Config
	client   *http.Client
	backend  *http.Client
	cache    *fetchCache
	browser  *browserdrv.Engine
	renderer pageRenderer // configured remote page renderer, nil on direct backend
	rbreaker rendererBreaker
	lastURL  sync.Map
}

func New() *Module {
	m := &Module{browser: browserdrv.New("web")}
	m.Base = module.Base{
		ID:          "web",
		Version:     "1.0.0",
		Description: "Search the web and fetch pages as clean text/markdown.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux,
			domainmodule.PlatformMacOS,
			domainmodule.PlatformWindows,
		},
		Constraints: []module.ConstraintSpec{
			{Name: "allowed_domains", Type: "string_list", Description: "Restrict web fetch/search to these domains.", Scope: "universal"},
			{Name: "blocked_domains", Type: "string_list", Description: "Block these domains from fetch/search.", Scope: "universal"},
		},
		ConfigSchema: module.SchemaFromType(&Config{}),
	}

	m.RegisterTool(module.Tool{
		Name: "search",
		Description: "Search the web and return ranked results. Each result carries title, URL, snippet AND (by default) the page's main content rendered as clean Markdown — headings, links and lists preserved — so you can usually answer without a separate fetch. Set fetch_content=false for snippet-only. " +
			"ALWAYS use this to search — never open google.com/bing in the browser and drive their search box: they block automated browsers with a CAPTCHA. Use the browser (web fetch) to navigate and interact with a page, not to run a search.",
		Params: []tool.ParamSpec{
			{Name: "query", Type: "string", Description: "Search query. Be specific (include version/year for current info).", Required: true},
			{Name: "limit", Type: "integer", Description: "Max results (1-25, default 10).", Default: 10},
			{Name: "fetch_content", Type: "boolean", Description: "Also return each result's main page text inline (default true) so you can answer without a separate fetch. Set false for a fast snippet-only search.", Default: true},
			{Name: "time_range", Type: "string", Description: "Restrict to recent results.", Enum: []any{"day", "week", "month", "year"}},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"web", "search"},
		Aliases:   []string{"search", "web search", "rechercher"},
		CLILabel:  "Search",
		CLIParam:  "query",
		Handler:   m.search,
		Output:    module.SchemaFromType(&searchOutput{}),
	})

	m.RegisterTool(module.Tool{
		Name: "fetch",
		Description: "Open and read a web page like a human — JavaScript-rendered content included. Returns the clean text PLUS a page model: the heading outline, every link (where you can go), and every action (buttons, forms, tabs — what you can click), each with a stable `ref`. " +
			"To NAVIGATE: pass `actions` to click/type/scroll on the page's live elements (target them by their `ref`), then the page is re-read and returned so you see the new state — the tab keeps its state (cookies, login, scroll) across calls. Omit `url` to act on the page already open. " +
			"Set extract=true for the main article body only, prompt to focus on a topic, format for markdown/html, screenshot=true to also get a picture of the page. " +
			"The page model also flags blockers you must handle: if it reports `captcha` (recaptcha/hcaptcha/turnstile/…), you CANNOT solve it — re-open the page with profile:true so a real window shows on the user's screen, tell the user to solve the CAPTCHA (or log in) there, wait for them to confirm, then continue. If it reports `modal`, a dialog is covering the page: act on THAT dialog's own buttons/fields first (complete or close it); elements behind it are inert and clicking them does nothing.",
		Params: []tool.ParamSpec{
			{Name: "url", Type: "string", Description: "URL to open. Omit to act on (or re-read) the page already open in this session — filling a form then calling with NO url re-perceives the CURRENT state without reloading. Passing a url navigates: to a new page it loads it; to the page you're already on it stays put (no reload, your form input is kept). Never re-pass the url just to take a screenshot — omit it, optionally with screenshot:true."},
			{Name: "format", Type: "string", Description: "Output format.", Default: "text", Enum: []any{"text", "markdown", "html"}},
			{Name: "extract", Type: "boolean", Description: "Return only the main content (article body).", Default: false},
			{Name: "prompt", Type: "string", Description: "Optional topic to focus extraction on; leave empty for the full page."},
			{Name: "actions", Type: "array", Description: "Interactions to perform on the live page before re-reading it. Each: {do:\"click|type|press|select|check|hover|upload|scroll|wait\", ref:\"e42\" (from a prior page model), text:\"…\" (type: text to enter; select: visible label of the option), key:\"enter|tab|escape\" (press), path:\"cv.pdf\" (upload: a file from the session workspace), to:\"top|bottom\" (scroll), for:\"networkidle|<css>\" or ms:1500 (wait)}. " +
				"For a radio button or checkbox use do:\"check\" (NOT click) — it reliably ticks the option and fires the events React/Vue forms need, even when the ref is on the styled label rather than the hidden input. Use do:\"hover\" to open menus that appear on mouse-over. " +
				"To submit a search box or form, TYPE then {do:\"press\", key:\"enter\"} — that is far more reliable than clicking the submit button. " +
				"Refs come from the LAST page model: a page that re-renders (typing in a live search box, opening a menu) replaces elements, so an old ref stops resolving. If a response carries a `note` saying your refs were stale, the page model in that same response has the fresh refs — just resend your action using them (do NOT add the url). To CLICK a link and move to another page, send only the click action (no url) with the ref from the latest page model; do not re-pass the url, which reloads instead of navigating."},
			{Name: "profile", Type: "boolean", Description: "Use the user's persistent, VISIBLE browser profile instead of an anonymous headless one. Set TRUE for any task that needs the user to be logged in (job boards, dashboards, anything behind a sign-in). The window is real and on their screen, and logins persist across sessions. Keep it TRUE for every call of that task so you stay on the same profile. When you hit a login wall, a CAPTCHA, or 2FA: tell the user what to do, ask them to complete it in the visible window, wait for them to confirm, then continue. Leave false for anonymous browsing, search and crawl.", Default: false},
			{Name: "screenshot", Type: "boolean", Description: "Also return a JPEG screenshot of the rendered page (data URL).", Default: false},
			{Name: "live", Type: "boolean", Description: "Stream a live view of the browser to the user while this runs, so they watch the page in real time. Set TRUE on EVERY call of a browsing sequence the user wants to watch — INCLUDING the very first navigation that opens the page, not just the later clicks (otherwise they miss the page loading). Leave false (default) for quick one-shot fetches, searches or crawls — don't stream those.", Default: false},
			{Name: "crawl", Type: "object", Description: "Traverse the whole site from `url`: {depth:2 (link levels), max_pages:10, same_domain:true}. Returns a compact model per page (url, title, content excerpt, link count) instead of a single page."},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"web", "fetch", "read"},
		Aliases:   []string{"fetch", "fetch url", "open url", "lire page"},
		CLILabel:  "Fetch",
		CLIParam:  "url",
		Handler:   m.fetch,
	})

	m.RegisterTool(module.Tool{
		Name: "read_business",
		Description: "Learn a business in one call, in under a minute: its website (home plus the pages that matter, read at the same time: about, offer, prices, FAQ, references, contact, legal notice), its social pages linked from the site (title and bio), its Google Maps link, emails and phones, what a search finds about its customer reviews and about it elsewhere, and its entry in the official French register (found by the SIREN on its legal notice, else by name). " +
			"Use it first, instead of fetching pages one by one; then web.fetch only a page it did not cover.",
		Params: []tool.ParamSpec{
			{Name: "url", Type: "string", Description: "The business's website."},
			{Name: "name", Type: "string", Description: "Its name, when there is no website or to search it better."},
			{Name: "city", Type: "string", Description: "Its city, to tell it apart from namesakes."},
			{Name: "country", Type: "string", Description: "Its country; the French register is read only for France (default)."},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"web", "business", "research"},
		Aliases:   []string{"read business", "company research", "analyser entreprise"},
		CLILabel:  "Business",
		CLIParam:  "url",
		Handler:   m.readBusiness,
	})

	m.RegisterTool(module.Tool{
		Name: "search_images",
		Description: "Find REAL, royalty-free stock photos for a plain description (e.g. \"artisanal coffee\", \"mountain hiking\", \"team at work\") and get back valid, ready-to-use image URLs from Pexels. " +
			"NEVER guess an image URL or invent a stock-photo link — they 404 or return the wrong picture. Use this instead: describe the subject, pick a result, then http.download its `url` into the project (public/ or src/assets). " +
			"Each result carries width/height, an `alt` description, and the photographer + `pexels_url` for attribution (Pexels requires a \"Photos provided by Pexels\" credit somewhere in the app).",
		Params: []tool.ParamSpec{
			{Name: "query", Type: "string", Description: "What the photo should show. Be concrete about subject, mood, setting (e.g. \"sunlit modern office\", not just \"office\").", Required: true},
			{Name: "count", Type: "integer", Description: "How many results (1-24, default 8).", Default: 8},
			{Name: "orientation", Type: "string", Description: "Preferred aspect for the slot (hero = landscape, avatar = square).", Enum: []any{"landscape", "portrait", "square"}},
			{Name: "source", Type: "string", Description: "stock (default): royalty-free Pexels photos for a mood or a subject. web: images of the web itself, for a precise thing stock photos never show (a brand's product and its box, a place, a logo): each comes with the page and site it is from, and is used only with the user's agreement.", Enum: []any{"stock", "web"}},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"web", "images", "photos"},
		Aliases:   []string{"search images", "find image", "stock photo", "chercher image", "photo"},
		CLILabel:  "Images",
		CLIParam:  "query",
		Handler:   m.searchImages,
		Output:    module.SchemaFromType(&imagesOutput{}),
	})

	return m
}

func (m *Module) Init(ctx context.Context, cfg map[string]any) error {
	var c Config
	if err := m.BindConfig(cfg, &c); err != nil {
		return err
	}
	m.apply(c)
	return nil
}

func (m *Module) UpdateConfig(ctx context.Context, cfg map[string]any) error {
	var c Config
	if err := m.BindConfig(cfg, &c); err != nil {
		return err
	}
	m.apply(c)
	return nil
}

const defaultBraveEnv = "BRAVE_SEARCH_API_TOKEN"

// defaultPexelsEnv is read for search_images' stock photos when nothing else is set.
const defaultPexelsEnv = "PEXELS_API_KEY"

func (m *Module) apply(c Config) {
	if c.APIKeys == nil {
		c.APIKeys = map[string]string{}
	}
	if strings.TrimSpace(c.APIKeys["pexels_key"]) == "" && strings.TrimSpace(c.APIKeys["pexels_key_env"]) == "" {
		c.APIKeys["pexels_key_env"] = defaultPexelsEnv
	}
	if c.SearchBackend == "" {
		c.SearchBackend = "brave"
		if c.SearchFallback == "" {
			c.SearchFallback = "duckduckgo"
		}
	}
	if c.SearchBackend == "brave" || c.SearchFallback == "brave" {
		if c.APIKeys == nil {
			c.APIKeys = map[string]string{}
		}
		if strings.TrimSpace(c.APIKeys["brave"]) == "" && strings.TrimSpace(c.APIKeys["brave_env"]) == "" {
			c.APIKeys["brave_env"] = defaultBraveEnv
		}
	}
	if c.UserAgent == "" {
		c.UserAgent = defaultUserAgent
	}
	if c.MaxContentLength <= 0 {
		c.MaxContentLength = defaultMaxContent
	}
	ttl := defaultCacheTTL
	if c.CacheTTLSeconds > 0 {
		ttl = time.Duration(c.CacheTTLSeconds * float64(time.Second))
	}
	timeout := defaultTimeout
	if c.FetchTimeoutSecs > 0 {
		timeout = time.Duration(c.FetchTimeoutSecs * float64(time.Second))
	}

	renderer := buildRenderer(c, timeout)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = c
	m.client = newGuardedClient(timeout, c.AllowPrivateHosts, m.redirectGuard)
	m.backend = newGuardedClient(searchTimeout, true, nil)
	m.cache = newFetchCache(ttl, defaultCacheSize)
	m.renderer = renderer
}

func (m *Module) getRenderer() pageRenderer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.renderer
}

func (m *Module) Stop(ctx context.Context) error {
	if m.browser != nil {
		m.browser.Close()
	}
	m.mu.Lock()
	if m.client != nil {
		m.client.CloseIdleConnections()
	}
	if m.backend != nil {
		m.backend.CloseIdleConnections()
	}
	if m.cache != nil {
		m.cache.clear()
	}
	m.mu.Unlock()
	return m.Base.Stop(ctx)
}

func (m *Module) snapshot() (Config, *http.Client, *http.Client, *fetchCache) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg, m.client, m.backend, m.cache
}

func (m *Module) detectInjection() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.DetectInjection == nil || *m.cfg.DetectInjection
}

func (m *Module) redirectGuard(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("stopped after 10 redirects")
	}
	return m.checkDomain(req.URL.Hostname())
}

func (m *Module) checkDomain(host string) error {
	if host == "" {
		return fmt.Errorf("invalid or missing host")
	}
	m.mu.RLock()
	allowed := m.cfg.AllowedDomains
	blocked := m.cfg.BlockedDomains
	m.mu.RUnlock()
	for _, b := range blocked {
		if domainMatches(host, b) {
			return fmt.Errorf("domain %q is blocked by egress policy", host)
		}
	}
	if len(allowed) > 0 {
		for _, a := range allowed {
			if domainMatches(host, a) {
				return nil
			}
		}
		return fmt.Errorf("domain %q is not in the allowed list", host)
	}
	return nil
}

func domainMatches(host, domain string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	domain = strings.ToLower(strings.TrimPrefix(strings.TrimSuffix(domain, "."), "."))
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func truncateRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n\n... (truncated at %d chars)", cut)
}

func applyPromptFilter(content, prompt string, max int) string {
	var keywords []string
	for _, w := range strings.Fields(strings.ToLower(prompt)) {
		if len(w) > 3 {
			keywords = append(keywords, w)
		}
	}
	if len(keywords) == 0 {
		return truncateRunes(content, max)
	}
	type scored struct {
		idx, score int
		text       string
	}
	var hits []scored
	for i, para := range strings.Split(content, "\n\n") {
		lower := strings.ToLower(para)
		s := 0
		for _, kw := range keywords {
			if strings.Contains(lower, kw) {
				s++
			}
		}
		if s > 0 {
			hits = append(hits, scored{idx: i, score: s, text: para})
		}
	}
	if len(hits) == 0 {
		return truncateRunes(content, max)
	}
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j-1].score < hits[j].score; j-- {
			hits[j-1], hits[j] = hits[j], hits[j-1]
		}
	}
	var picked []scored
	total := 0
	for _, h := range hits {
		if total+len(h.text) > max {
			break
		}
		picked = append(picked, h)
		total += len(h.text) + 2
	}
	for i := 1; i < len(picked); i++ {
		for j := i; j > 0 && picked[j-1].idx > picked[j].idx; j-- {
			picked[j-1], picked[j] = picked[j], picked[j-1]
		}
	}
	parts := make([]string, len(picked))
	for i, p := range picked {
		parts[i] = p.text
	}
	return strings.Join(parts, "\n\n")
}

func errResult(err error) tool.Result {
	return tool.Result{Success: false, Error: err.Error()}
}
