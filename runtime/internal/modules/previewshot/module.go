// Package previewshot renders headless screenshots of a session's BUILT preview
// so the project gallery can show a real thumbnail. It is a tiny, dedicated
// module kept SEPARATE from the `web` module ON PURPOSE:
//
//   - It runs in its own worker pool (config: workers.pools[id=previewshot]), so
//     a thumbnail render never burns runtime-daemon CPU or blocks it.
//   - `web` stays in-process because its live browser-view streams events via the
//     module event bus, and worker calls cannot carry that bus — workerising it
//     would silently kill the live view. This module never emits events: it only
//     returns the JPEG as call data, which crosses the worker IPC boundary fine.
package previewshot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

const (
	navTimeout  = 15 * time.Second        // navigate + load budget
	shotTimeout = 10 * time.Second        // screenshot budget (fresh, per-call)
	settleDelay = 1500 * time.Millisecond // fixed settle for SPA hydration/paint
	viewportW   = 1200
	viewportH   = 750
	jpegQuality = 60
)

type Module struct {
	module.Base

	mu      sync.Mutex
	browser *rod.Browser
	tabs    chan struct{}
}

const defaultMaxTabs = 2

func maxTabs() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("FLUXRT_PREVIEWSHOT_MAX_TABS"))); err == nil && n > 0 {
		return n
	}
	return defaultMaxTabs
}

func New() *Module {
	m := &Module{tabs: make(chan struct{}, maxTabs())}
	m.Base = module.Base{
		ID:          "previewshot",
		Version:     "1.0.0",
		Description: "Internal: headless screenshots of built session previews for project thumbnails.",
		SupportedPlatforms: []domainmodule.Platform{
			domainmodule.PlatformLinux,
			domainmodule.PlatformMacOS,
			domainmodule.PlatformWindows,
		},
	}
	m.RegisterTool(module.Tool{
		Name: "screenshot",
		Description: "Internal: render a URL headless and return an image data-URL " +
			"(JPEG for project thumbnails; PNG for agent vision via preview.snapshot).",
		Params: []tool.ParamSpec{
			{Name: "url", Type: "string", Description: "URL to screenshot.", Required: true},
			{Name: "kind", Type: "string", Description: "Content kind: \"html\" (default), \"pdf\", or \"embed\" (same as html with longer settle).", Required: false},
			{Name: "settle_ms", Type: "integer", Description: "Wait after load before capture (ms).", Required: false},
			{Name: "format", Type: "string", Description: "Image format: \"jpeg\" (default) or \"png\".", Required: false},
			{Name: "page", Type: "integer", Description: "PDF page to render (1-based). Ignored for html/embed.", Required: false},
			{Name: "width", Type: "integer", Description: "Render viewport width in px (0 = default). Match the live preview toggle.", Required: false},
			{Name: "height", Type: "integer", Description: "Render viewport height in px (0 = default).", Required: false},
			{Name: "storage", Type: "object", Description: "localStorage seeded before boot, to reproduce the live pane's state.", Required: false},
			{Name: "scroll_y", Type: "integer", Description: "Scroll position to restore after paint.", Required: false},
		},
		Internal:  true,
		RiskLevel: tool.RiskLow,
		Handler:   m.screenshot,
	})
	m.RegisterTool(module.Tool{
		Name:        "layout_check",
		Description: "Internal: open a page at several widths and list what a screen would show wrong (overflow, small controls, tiny text, cut words, missing pictures); whole-page JPEGs for the widths in shots.",
		Params: []tool.ParamSpec{
			{Name: "url", Type: "string", Description: "URL to check.", Required: true},
			{Name: "widths", Type: "array", Items: &tool.ParamSpec{Type: "integer"}, Description: "Viewport widths in px; default 320, 390, 768, 1024, 1440."},
			{Name: "shots", Type: "array", Items: &tool.ParamSpec{Type: "integer"}, Description: "Widths to also capture as a whole page."},
		},
		Internal:  true,
		RiskLevel: tool.RiskLow,
		Handler:   m.layoutCheck,
	})
	return m
}

// ensureBrowser lazily launches one headless Chromium and keeps it for reuse.
// The launch is guarded; page operations run concurrently on their own tabs.
func (m *Module) ensureBrowser() (*rod.Browser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.browser != nil {
		return m.browser, nil
	}
	l := launcher.New().Headless(true).
		Set("no-sandbox").
		Set("disable-gpu").
		Set("disable-dev-shm-usage").
		Set("disable-background-networking").
		Set("mute-audio")
	if bin, ok := headlessBrowserBin(); ok {
		l = l.Bin(bin)
	}
	ctrl, err := l.Launch()
	if err != nil {
		return nil, fmt.Errorf("headless browser unavailable: %w", err)
	}
	br := rod.New().ControlURL(ctrl)
	if err := br.Connect(); err != nil {
		return nil, fmt.Errorf("connect browser: %w", err)
	}
	m.browser = br
	return br, nil
}

type screenshotParams struct {
	URL      string `json:"url"`
	Kind     string `json:"kind"`
	SettleMs int    `json:"settle_ms"`
	Format   string `json:"format"`
	Page     int    `json:"page"`
	Width    int    `json:"width"`  // render viewport width; 0 = default
	Height   int    `json:"height"` // render viewport height; 0 = default
	// Live-state reproduction: seed localStorage before the app boots and scroll
	// after it paints, so a headless shot matches the live pane's current state.
	Storage map[string]string `json:"storage"`
	ScrollY int               `json:"scroll_y"`
}

func (m *Module) screenshot(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p screenshotParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err.Error()), nil
	}
	target := strings.TrimSpace(p.URL)
	if target == "" {
		return errResult("url is required"), nil
	}
	format := strings.ToLower(strings.TrimSpace(p.Format))
	if format == "" {
		format = "jpeg"
	}
	if format != "jpeg" && format != "png" {
		return errResult(`format must be "jpeg" or "png"`), nil
	}
	select {
	case m.tabs <- struct{}{}:
		defer func() { <-m.tabs }()
	case <-ctx.Done():
		return errResult("preview capture busy, try again shortly"), nil
	}
	br, err := m.ensureBrowser()
	if err != nil {
		return errResult(err.Error()), nil
	}

	page, err := br.Page(proto.TargetCreateTarget{})
	if err != nil {
		return errResult("open tab: " + err.Error()), nil
	}
	page = page.Context(ctx)
	defer func() { _ = page.Close() }()

	vw, vh := viewportW, viewportH
	if p.Width > 0 {
		vw = p.Width
	}
	if p.Height > 0 {
		vh = p.Height
	}
	_ = page.SetViewport(&proto.EmulationSetDeviceMetricsOverride{
		Width: vw, Height: vh, DeviceScaleFactor: 1,
	})

	settle := settleDelay
	if p.SettleMs > 0 {
		settle = time.Duration(p.SettleMs) * time.Millisecond
	}

	var buf []byte
	pageNum, pageCount := 1, 1
	if strings.EqualFold(p.Kind, "pdf") {
		var meta pdfRenderMeta
		buf, meta, err = m.renderPDF(ctx, page, target, format, p.Page)
		if meta.Page > 0 {
			pageNum = meta.Page
		}
		if meta.PageCount > 0 {
			pageCount = meta.PageCount
		}
	} else {
		buf, err = m.renderHTML(ctx, page, target, settle, format, p.Storage, p.ScrollY)
	}
	if err != nil {
		return errResult(err.Error()), nil
	}
	if len(buf) == 0 {
		return errResult("screenshot: empty buffer"), nil
	}
	mime := "image/jpeg"
	if format == "png" {
		mime = "image/png"
	}
	img := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(buf)
	return tool.Result{Success: true, Data: map[string]any{
		"image":      img,
		"mime":       mime,
		"page":       pageNum,
		"page_count": pageCount,
	}}, nil
}

// renderHTML navigates to a built web preview and screenshots the viewport.
// settle is how long to wait after load before the shot — longer for embedded
// apps (excalidraw/univer) that fetch their workdir doc and paint a canvas
// asynchronously, so a short settle would capture a blank frame.
func (m *Module) renderHTML(ctx context.Context, page *rod.Page, target string, settle time.Duration, format string, storage map[string]string, scrollY int) ([]byte, error) {
	// Seed localStorage BEFORE any app script runs, so the app boots with the
	// same persisted state (auth/cart/theme) the live pane has. Same origin as
	// the live serve, so the keys line up.
	if len(storage) > 0 {
		if b, mErr := json.Marshal(storage); mErr == nil {
			_, _ = page.EvalOnNewDocument(
				`(function(){try{var m=` + string(b) +
					`;for(var k in m){try{localStorage.setItem(k,m[k])}catch(e){}}}catch(e){}})()`)
		}
	}
	if err := page.Timeout(navTimeout).Navigate(target); err != nil {
		return nil, fmt.Errorf("navigate: %w", err)
	}
	if err := page.Timeout(navTimeout).WaitLoad(); err != nil {
		return nil, fmt.Errorf("wait load: %w", err)
	}
	// Fixed settle instead of WaitStable: the served preview runs a live-agent
	// shim whose timers/polling keep the page perpetually "active", so WaitStable
	// never returns and would eat the whole budget.
	select {
	case <-time.After(settle):
	case <-ctx.Done():
		return nil, fmt.Errorf("capture canceled")
	}
	// Match the live pane's scroll position, then let the reflow paint.
	if scrollY > 0 {
		_, _ = page.Eval(fmt.Sprintf("() => window.scrollTo(0, %d)", scrollY))
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			return nil, fmt.Errorf("capture canceled")
		}
	}
	buf, err := page.Timeout(shotTimeout).Screenshot(false, shotOpts(format))
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w", err)
	}
	return buf, nil
}

func shotOpts(format string) *proto.PageCaptureScreenshot {
	if strings.EqualFold(format, "png") {
		return &proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatPng}
	}
	return &proto.PageCaptureScreenshot{
		Format:  proto.PageCaptureScreenshotFormatJpeg,
		Quality: intPtr(jpegQuality),
	}
}

func (m *Module) Stop(ctx context.Context) error {
	m.mu.Lock()
	if m.browser != nil {
		_ = m.browser.Close()
		m.browser = nil
	}
	m.mu.Unlock()
	return m.Base.Stop(ctx)
}

func errResult(msg string) tool.Result { return tool.Result{Success: false, Error: msg} }

func intPtr(v int) *int { return &v }
