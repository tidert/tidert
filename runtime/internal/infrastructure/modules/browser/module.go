// Package browser lets an agent drive a real browser: look at a page, act on
// it, read part of it.
//
// Separate from the web module on purpose. `web` is for reading the web —
// searching, fetching, crawling — and it does that anonymously and statelessly.
// Driving a browser is a different concern: it holds a session, it can change
// things, and it deserves its own permission. A module is FluxRT's unit of
// capability, so an app that may drive a browser says so in its YAML, and one
// that does not, cannot.
//
// Both modules share the same engine and the same page model, so a page never
// means two different things depending on which tool opened it.
package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/clientpage"
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/browserdrv"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/pageview"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safehttp"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

// Config is what an app may set in its YAML.
type Config struct {
	// Actions says whether the agent may act on a page at all. Whether a human
	// is asked first is not decided here: an app declares that under
	// capabilities.approve and the daemon asks.
	//
	//   none   look, never touch
	//   (else) act
	Actions string `json:"actions" yaml:"actions"`
	// Profile uses the user's own visible browser, where their logins live.
	Profile bool `json:"profile" yaml:"profile"`
	// Submit lets the agent press a control that posts a form. Declared by the
	// app, never by the agent.
	Submit bool `json:"submit" yaml:"submit"`
	// Budget caps one observation, in bytes of page model.
	Budget int `json:"budget" yaml:"budget"`
}

type Module struct {
	module.Base

	mu     sync.RWMutex
	cfg    Config
	engine *browserdrv.Engine
	// previews: sessions whose current page is their own app's preview, opened
	// with open(preview:true), with the host it is served from.
	previewMu sync.Mutex
	previews  map[string]string
}

// Resolvers are wired by the daemon at boot.
type Resolvers struct {
	// Preview returns the URL serving this session's built app and the host it
	// is served from. ok=false when the session has nothing built to preview.
	Preview func(ctx context.Context) (url, host string, ok bool)
}

var (
	setupMu   sync.Mutex
	resolvers Resolvers
)

func Setup(r Resolvers) {
	setupMu.Lock()
	defer setupMu.Unlock()
	resolvers = r
}

func currentResolvers() Resolvers {
	setupMu.Lock()
	defer setupMu.Unlock()
	return resolvers
}

// The size of the person's preview pane, per session: the preview tab lays out
// at that size so its live view fills the pane exactly.
var (
	viewportMu sync.Mutex
	viewports  = map[string][2]int{}
	instances  []*Module
)

// SetPreviewViewport records the preview pane's size for a session and applies
// it to the session's preview tab if one is open. ctx carries the identity of
// the session's owner (the browser instance is per user).
func SetPreviewViewport(ctx context.Context, sessionID string, width, height int) error {
	if sessionID == "" || width < 200 || height < 200 {
		return fmt.Errorf("invalid viewport")
	}
	viewportMu.Lock()
	viewports[sessionID] = [2]int{width, height}
	mods := append([]*Module(nil), instances...)
	viewportMu.Unlock()
	for _, m := range mods {
		if err := m.engine.SetViewport(ctx, sessionID+"#preview", false, width, height); err != nil {
			return err
		}
	}
	return nil
}

func previewViewport(sessionID string) (int, int, bool) {
	viewportMu.Lock()
	defer viewportMu.Unlock()
	v, ok := viewports[sessionID]
	return v[0], v[1], ok
}

func New() *Module {
	m := &Module{engine: browserdrv.New("browser")}
	viewportMu.Lock()
	instances = append(instances, m)
	viewportMu.Unlock()
	m.Base = module.Base{
		ID:          "browser",
		Version:     "1.0.0",
		Description: "Drive a real browser: see a page, act on it, read part of it.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux,
			domainmodule.PlatformMacOS,
			domainmodule.PlatformWindows,
		},
		Constraints: []module.ConstraintSpec{
			{Name: "actions", Type: "string", Description: "none = look, never touch. Anything else = act. Asking a human first is capabilities.approve, not this.", Scope: "universal"},
		},
		ConfigSchema: module.SchemaFromType(&Config{}),
	}

	m.RegisterTool(module.Tool{
		Name: "open",
		Description: "See a page: the things you can act on, each with a `ref` you use in `act`. " +
			"Omit `url` to see the page the person you are talking to has open right now — when " +
			"they have one, that page is the only one you get, and passing a url will NOT take " +
			"them elsewhere. Give a `url` to open it in your own browser, which is what happens " +
			"when there is no page of theirs. Call it once per page: after acting, `act` already " +
			"returns what changed, and opening again would reload and throw away what you did. " +
			"The refs are between you and the page — never quote one to a person, name what they " +
			"can see instead.",
		Params: []tool.ParamSpec{
			{Name: "url", Type: "string", Description: "Address to open in your own browser. Omit to look at the page the person already has open."},
			{Name: "preview", Type: "boolean", Description: "Open the app you are building, live, exactly as its users get it (no url needed). The person watches this same browser in their preview."},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"browser", "navigate"},
		Aliases:   []string{"open", "open page", "ouvrir"},
		Handler:   m.open,
	})

	m.RegisterTool(module.Tool{
		Name: "act",
		Description: "Do things on the page already open, then get back WHAT CHANGED — not the " +
			"whole page. Each action: {do:\"click|type|press|select|check|hover|scroll|wait|upload\", " +
			"ref:\"e12\" (from the page), text:\"…\" (type: what to enter; select: the option's " +
			"visible label), key:\"enter|tab|escape\", clear:true (empty a field before typing), " +
			"to:\"top|bottom\" (scroll), for:\"networkidle\" or ms:1500 (wait)}. " +
			"Send several at once when they belong together — filling a form is one call, not six.",
		Params: []tool.ParamSpec{
			{Name: "actions", Type: "array", Description: "The steps to carry out, in order.", Required: true},
		},
		RiskLevel:    tool.RiskHigh,
		Irreversible: true,
		Tags:         []string{"browser", "interact"},
		Aliases:      []string{"act", "click", "fill", "agir"},
		Handler:      m.act,
	})

	m.RegisterTool(module.Tool{
		Name: "read",
		Description: "Read the text of the page, or of one region of it. Give a `ref` to read " +
			"just that part. The page listing deliberately carries no prose, so you pay for " +
			"text only when you actually need to read it.",
		Params: []tool.ParamSpec{
			{Name: "ref", Type: "string", Description: "Region to read. Omit for the page's main content."},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"browser", "read"},
		Aliases:   []string{"read", "lire"},
		Handler:   m.read,
	})
	return m
}

func (m *Module) Init(_ context.Context, raw map[string]any) error {
	var cfg Config
	if len(raw) > 0 {
		b, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &cfg); err != nil {
			return err
		}
	}
	if cfg.Budget <= 0 {
		cfg.Budget = pageview.DefaultBudget
	}
	m.mu.Lock()
	m.cfg = cfg
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop(context.Context) error {
	m.engine.Close()
	return nil
}

// guard turns the app's setting into the rule the shared orchestration enforces.
func (m *Module) guard() pageview.Guard {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if strings.EqualFold(strings.TrimSpace(m.cfg.Actions), "none") {
		return pageview.ReadOnly{}
	}
	return pageview.AllowAll{}
}

// engineFor picks what to drive.
//
// A visitor's own page wins whenever there is one: it is the session they are
// already signed into, on the site that embedded us, and what the agent does
// there they watch happen. Falling back to the daemon's own browser is for
// every other case — a chat inside FluxRT, a background run — where there is
// no host page at all.
func (m *Module) engineFor(ctx context.Context, approved bool) pageview.Engine {
	id, _ := tool.IdentityFromContext(ctx)
	if d := clientpage.For(id.SessionID); d != nil {
		return d
	}
	return m.driver(ctx, approved)
}

func (m *Module) driver(ctx context.Context, approved bool) *driver {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, _ := tool.IdentityFromContext(ctx)
	d := &driver{
		engine:     m.engine,
		sessionKey: id.SessionID,
		profile:    m.cfg.Profile,
		timeout:    browserdrv.DefaultTimeout,
		domainOK:   func(string) error { return nil },
		approved:   approved,
	}
	if host := m.previewHost(id.SessionID); host != "" {
		previewTab(d, id.SessionID, host)
	}
	return d
}

// previewTab points a driver at the session's preview tab. The app is served
// by this daemon, a private address the browser otherwise refuses: only that
// host is let through, every other host keeps the public-only rule. The tab
// gets its own key so its request rules never leak into the agent's other tab.
func previewTab(d *driver, sessionID, host string) {
	d.sessionKey = sessionID + "#preview"
	d.profile = false
	d.allowPriv = true
	d.domainOK = func(h string) error {
		if strings.EqualFold(h, host) {
			return nil
		}
		return publicHost(h)
	}
}

func publicHost(host string) error {
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		if safehttp.BlockedIP(ip) {
			return fmt.Errorf("blocked address %s", ip)
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(context.Background(), host)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", host, err)
	}
	for _, ipa := range ips {
		if safehttp.BlockedIP(ipa.IP) {
			return fmt.Errorf("%s resolves to forbidden address %s", host, ipa.IP)
		}
	}
	return nil
}

func (m *Module) previewHost(sessionID string) string {
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	return m.previews[sessionID]
}

func (m *Module) setPreview(sessionID, host string) {
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	if host == "" {
		delete(m.previews, sessionID)
		return
	}
	if m.previews == nil {
		m.previews = map[string]string{}
	}
	m.previews[sessionID] = host
}

func (m *Module) submit() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.Submit
}

func (m *Module) budget() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.Budget
}

type openParams struct {
	URL     string `json:"url"`
	Preview bool   `json:"preview"`
}

func (m *Module) open(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p openParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	// A visitor's page is where they already are; we do not navigate it out
	// from under them. Opening a URL is for the browser we own.
	id, _ := tool.IdentityFromContext(ctx)
	if cp := clientpage.For(id.SessionID); cp != nil {
		page, err := cp.Observe(ctx)
		if err != nil {
			return errResult(err), err
		}
		fitted := page.Fit(m.budget())
		data := map[string]any{"page": fitted.Compact()}
		if note := elsewhere(p.URL, page.URL); note != "" {
			data["note"] = note
		}
		return tool.Result{Success: true, Data: data}, nil
	}
	target := p.URL
	if p.Preview {
		r := currentResolvers()
		if r.Preview == nil {
			err := fmt.Errorf("there is no app preview in this session")
			return errResult(err), err
		}
		u, host, ok := r.Preview(ctx)
		if !ok {
			err := fmt.Errorf("the app is not built yet: build it (npm run build in web/), then open the preview")
			return errResult(err), err
		}
		m.setPreview(id.SessionID, host)
		target = u
	} else {
		m.setPreview(id.SessionID, "")
	}
	d := m.driver(ctx, false)
	if _, err := d.engine.Navigate(ctx, d.sessionKey, target, d.allowPriv, d.timeout,
		d.domainOK, false, true, d.profile); err != nil {
		return errResult(err), err
	}
	if p.Preview {
		if w, h, ok := previewViewport(id.SessionID); ok {
			_ = d.engine.SetViewport(ctx, d.sessionKey, false, w, h)
		}
	}
	page, err := d.Observe(ctx)
	if err != nil {
		return errResult(err), err
	}
	page = page.Fit(m.budget())
	return tool.Result{Success: true, Data: map[string]any{"page": page.Compact()}}, nil
}

// elsewhere says why a url did not take anyone anywhere. Without it an agent
// asked for one page, got another, and invented a reason for the difference.
func elsewhere(asked, current string) string {
	if asked == "" || sameURL(asked, current) {
		return ""
	}
	return "You are looking at " + current + ", the page they already have open. " +
		"Their browser is theirs: you cannot navigate it, and calling open again with " +
		"another url will return this same page. To get them to " + asked + ", give them " +
		"the link, or answer from what you have — this page, or your other sources."
}

// sameURL compares as a person would: fragment and trailing slash are not a
// different page, and a relative link resolves against where they are.
func sameURL(asked, current string) bool {
	cu, err := url.Parse(current)
	if err != nil {
		return false
	}
	au, err := url.Parse(strings.TrimSpace(asked))
	if err != nil {
		return false
	}
	strip := func(u *url.URL) string {
		v := *u
		v.Fragment = ""
		return strings.TrimSuffix(v.String(), "/")
	}
	return strip(cu.ResolveReference(au)) == strip(cu)
}

type actParams struct {
	Actions pageview.Actions `json:"actions"`
}

func (m *Module) act(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p actParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	res, err := pageview.Run(ctx, m.engineFor(ctx, m.submit()), m.guard(), p.Actions, m.budget())
	if err != nil {
		out := map[string]any{"error": err.Error(), "actions_done": res.Done}
		if res.Page != nil {
			out["page"] = res.Page.Compact()
		}
		return tool.Result{Success: false, Data: out, Error: err.Error()}, nil
	}
	return tool.Result{Success: true, Data: map[string]any{
		"result":       res.Compact(),
		"actions_done": res.Done,
	}}, nil
}

type readParams struct {
	Ref string `json:"ref"`
}

func (m *Module) read(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p readParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	id, _ := tool.IdentityFromContext(ctx)
	var text string
	var err error
	if cp := clientpage.For(id.SessionID); cp != nil {
		text, err = cp.Read(ctx, p.Ref, pageview.DefaultReadBudget)
	} else {
		text, err = m.driver(ctx, false).readRegion(ctx, p.Ref, pageview.DefaultReadBudget)
	}
	if err != nil {
		return errResult(err), err
	}
	if strings.TrimSpace(text) == "" {
		return tool.Result{Success: true, Data: map[string]any{
			"text": "", "note": "nothing readable there — check the ref, or omit it for the page's main content",
		}}, nil
	}
	return tool.Result{Success: true, Data: map[string]any{"text": text}}, nil
}

func errResult(err error) tool.Result {
	return tool.Result{Success: false, Error: fmt.Sprintf("%v", err)}
}

var _ = time.Second
