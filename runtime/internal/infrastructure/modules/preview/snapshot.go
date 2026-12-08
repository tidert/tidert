package preview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

// SnapshotTarget is a capturable preview URL for a session (built HTML, PDF, or
// embedded web-static shell). Resolved by the daemon — agents never pass URLs.
type SnapshotTarget struct {
	URL      string
	Kind     string // "html" | "pdf" | "embed"
	SettleMs int
	Page     int // 1-based PDF page; ignored for html/embed
	// Headless render viewport (html/embed only). 0 = previewshot's default.
	// Set to match the LIVE preview toggle so the captured image is exactly what
	// the user is watching in the pane at that width.
	Width  int
	Height int
	// Live-state reproduction (html/embed only): the SPA hash route, persisted
	// localStorage, and scroll position captured from the live pane, so the
	// headless render lands on the SAME page/state the user is looking at
	// instead of a cold reload of the home route.
	Route   string
	Storage map[string]string
	ScrollY int
}

// CaptureResult is one rendered preview frame plus PDF page metadata when known.
type CaptureResult struct {
	Bytes     []byte
	Mime      string
	Page      int
	PageCount int
}

// SnapshotBackend is wired by the daemon so preview.snapshot can resolve a
// session's live/built preview and capture it via the headless previewshot pool.
type SnapshotBackend struct {
	Resolve func(appID, sessionID string) (SnapshotTarget, error)
	Capture func(ctx context.Context, t SnapshotTarget, format string) (CaptureResult, error)
}

var snapshotBackend atomic.Pointer[SnapshotBackend]

// SetSnapshotBackend installs the daemon-side resolve/capture hooks. Safe to
// call once at bootstrap; later calls replace the backend (tests).
func SetSnapshotBackend(b SnapshotBackend) {
	cp := b
	snapshotBackend.Store(&cp)
}

const (
	snapshotPath            = "snapshot.png"
	snapshotReadyPath       = "snapshot.ready"
	snapshotMaxBytes        = 5 << 20 // keep under filesystem vision cap
	snapshotDefaultMaxPages = 4
	snapshotHardMaxPages    = 6
)

func (m *Module) registerSnapshot() {
	m.RegisterTool(module.Tool{
		Name: "snapshot",
		Description: "Take a visual screenshot of this session's preview (built web app, " +
			"embedded canvas app, or compiled PDF) and SEE it like a human — positions, " +
			"overlaps, cut-off labels, blank regions. Writes `snapshot.png` into the workdir " +
			"and returns the image for vision in the same call. For PDFs, pass `pages` " +
			"(`\"all\"`, `\"1-3\"`, `\"1,3\"`) or `page` to capture beyond page 1 (capped by " +
			"`max_pages`). Use after a meaningful change and before claiming the UI/layout " +
			"looks right. The shot reproduces the live pane's CURRENT state — same route, " +
			"persisted storage, and scroll — so it shows the page you and the user are " +
			"actually on, not a cold reload of the home screen. Prefer this over inventing PNG bytes yourself. Not a substitute " +
			"for `inspect` (which catches crashes, console errors, and failed requests) — " +
			"use both: inspect for health, snapshot for layout taste.",
		Params: []tool.ParamSpec{
			{
				Name:        "path",
				Type:        "string",
				Description: "Workdir-relative path for the primary PNG (default snapshot.png).",
				Default:     snapshotPath,
			},
			{
				Name:        "settle_ms",
				Type:        "integer",
				Description: "Extra wait after load before capture (ms). Raise for slow canvas apps if the shot looks blank.",
			},
			{
				Name:        "page",
				Type:        "integer",
				Description: "PDF page to capture (1-based). Ignored for HTML/embed. Prefer `pages` for ranges.",
			},
			{
				Name: "pages",
				Type: "string",
				Description: "PDF pages to capture: \"all\", a range \"1-3\", or a list \"1,3\". " +
					"Ignored for HTML/embed. Capped by max_pages.",
			},
			{
				Name:        "max_pages",
				Type:        "integer",
				Description: "Cap when pages=all or a large range (default 4, hard max 6).",
			},
			{
				Name: "viewport",
				Type: "string",
				Description: "Screen size to SEE the web preview at: \"mobile\" (375px), " +
					"\"tablet\" (768px), or \"desktop\" (wide). This drives the SAME live " +
					"toggle the user is watching — the pane visibly switches to that width — " +
					"and captures the image at exactly that size, so you see what the user " +
					"sees. Omit to capture the current live viewport. Ignored for PDFs. " +
					"Use this to check responsiveness instead of toggling then snapshotting.",
			},
		},
		RiskLevel: tool.RiskLow,
		Tags:      []string{"preview", "vision", "screenshot", "layout"},
		Aliases:   []string{"screenshot preview", "see preview", "vision snapshot"},
		CLILabel:  "Snapshot preview",
		Handler:   m.snapshot,
	})
}

type snapshotParams struct {
	Path     string `json:"path"`
	SettleMs int    `json:"settle_ms"`
	Page     int    `json:"page"`
	Pages    string `json:"pages"`
	MaxPages int    `json:"max_pages"`
	Viewport string `json:"viewport"`
}

// viewportDims maps a semantic viewport to the headless render size, matching
// the web preview toggle (mobile 375 / tablet 768 / desktop wide). Unknown or
// empty → (0,0) meaning "leave previewshot's default".
func viewportDims(vp string) (w, h int) {
	switch strings.ToLower(strings.TrimSpace(vp)) {
	case "mobile", "phone":
		return 375, 812
	case "tablet":
		return 768, 1024
	case "desktop", "wide":
		return 1280, 800
	}
	return 0, 0
}

// hashRoute returns the SPA hash route ("#/checkout") from a live page URL, so
// a headless re-render lands on the same HashRouter route instead of home.
// Empty when there is no hash or only a bare "#".
func hashRoute(u string) string {
	i := strings.IndexByte(u, '#')
	if i < 0 {
		return ""
	}
	h := u[i:]
	if h == "#" || h == "#/" {
		return ""
	}
	return h
}

type pageShot struct {
	Page  int
	Path  string
	Bytes []byte
	Mime  string
}

func (m *Module) snapshot(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p snapshotParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return tool.Result{Success: false, Error: "invalid parameters: " + err.Error()}, nil
		}
	}
	rel := strings.TrimSpace(p.Path)
	if rel == "" {
		rel = snapshotPath
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	if rel == "." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") {
		return tool.Result{Success: false, Error: "invalid snapshot path"}, nil
	}

	id, ok := tool.IdentityFromContext(ctx)
	if !ok || id.AppID == "" || id.SessionID == "" {
		return tool.Result{Success: false, Error: "preview.snapshot is only available inside a session"}, nil
	}

	backend := snapshotBackend.Load()
	if backend == nil || backend.Resolve == nil || backend.Capture == nil {
		return tool.Result{
			Success: false,
			Error:   "preview.snapshot is not configured on this daemon (missing capture backend)",
		}, nil
	}

	target, err := backend.Resolve(id.AppID, id.SessionID)
	if err != nil {
		return tool.Result{Success: false, Error: err.Error()}, nil
	}
	if strings.TrimSpace(target.URL) == "" {
		return tool.Result{
			Success: false,
			Error: "No capturable preview for this session yet. Build the app (or compile the PDF), " +
				"keep the Preview pane open, and try again.",
		}, nil
	}
	if p.SettleMs > 0 {
		target.SettleMs = p.SettleMs
	}

	// See the LIVE pane like a human (html/embed only). A PDF has no viewport
	// or client state.
	if !strings.EqualFold(target.Kind, "pdf") {
		vp := strings.ToLower(strings.TrimSpace(p.Viewport))
		if vp != "" && shared.Live(id.AppID, id.SessionID) {
			// Explicit request: flip the SAME live toggle the user watches (the
			// pane visibly switches) and wait for the shim to confirm. Best-effort.
			vpCtx, vpCancel := context.WithTimeout(ctx, 6*time.Second)
			_, _ = shared.Submit(vpCtx, id.AppID, id.SessionID, Command{
				ID: m.nextID(), Do: "viewport", Text: vp,
			})
			vpCancel()
		}
		// Read the live pane's current state once and reproduce it in the headless
		// render: same route, same persisted storage, same scroll — so the shot is
		// the page the user is actually on, not a cold reload of the home route.
		if snap, ok := shared.Observe(id.AppID, id.SessionID); ok {
			if vp == "" {
				vp = strings.ToLower(strings.TrimSpace(snap.Viewport))
			}
			target.Route = hashRoute(snap.URL)
			target.Storage = snap.Storage
			target.ScrollY = snap.ScrollY
		}
		if w, h := viewportDims(vp); w > 0 {
			target.Width, target.Height = w, h
		}
	}

	wantPages, wantAll, err := resolveSnapshotPages(p.Pages, p.Page)
	if err != nil {
		return tool.Result{Success: false, Error: err.Error()}, nil
	}
	maxPages := p.MaxPages
	if maxPages <= 0 {
		maxPages = snapshotDefaultMaxPages
	}
	if maxPages > snapshotHardMaxPages {
		maxPages = snapshotHardMaxPages
	}

	pp, hasPolicy := workdir.PathPolicyFromContext(ctx)
	if !hasPolicy || !pp.HasWorkdir() {
		return tool.Result{Success: false, Error: "no session workdir — cannot persist snapshot.png"}, nil
	}

	shotCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	isPDF := strings.EqualFold(target.Kind, "pdf")
	captureOne := func(pageNum int) (CaptureResult, error) {
		t := target
		if isPDF {
			t.Page = pageNum
		}
		return backend.Capture(shotCtx, t, "png")
	}

	firstWant := wantPages[0]
	first, err := captureOne(firstWant)
	if err != nil {
		return tool.Result{Success: false, Error: "snapshot capture failed: " + err.Error()}, nil
	}
	if err := validateShot(first); err != nil {
		return tool.Result{Success: false, Error: err.Error()}, nil
	}
	first = withMime(first)

	pageCount := 1
	if first.PageCount > 0 {
		pageCount = first.PageCount
	}
	gotPage := first.Page
	if gotPage < 1 {
		gotPage = firstWant
	}

	var pagesToCapture []int
	if isPDF {
		if wantAll {
			pagesToCapture = expandAllPages(pageCount, maxPages)
		} else {
			pagesToCapture = clampPages(wantPages, pageCount, maxPages)
		}
	} else {
		pagesToCapture = []int{1}
		pageCount = 1
		gotPage = 1
	}

	byPage := map[int]CaptureResult{gotPage: first}
	for _, pg := range pagesToCapture {
		if _, ok := byPage[pg]; ok {
			continue
		}
		res, err := captureOne(pg)
		if err != nil {
			return tool.Result{Success: false, Error: fmt.Sprintf("snapshot page %d failed: %s", pg, err.Error())}, nil
		}
		if err := validateShot(res); err != nil {
			return tool.Result{Success: false, Error: err.Error()}, nil
		}
		res = withMime(res)
		if res.PageCount > pageCount {
			pageCount = res.PageCount
		}
		key := res.Page
		if key < 1 {
			key = pg
		}
		byPage[key] = res
	}

	multipage := len(pagesToCapture) > 1
	var shots []pageShot
	for _, pg := range pagesToCapture {
		res, ok := byPage[pg]
		if !ok {
			continue
		}
		path := rel
		if multipage {
			if pg == 1 {
				path = rel
			} else {
				path = pageSnapshotPath(rel, pg)
			}
		}
		shots = append(shots, pageShot{Page: pg, Path: path, Bytes: res.Bytes, Mime: res.Mime})
		if multipage && pg == 1 {
			shots = append(shots, pageShot{Page: 1, Path: pageSnapshotPath(rel, 1), Bytes: res.Bytes, Mime: res.Mime})
		}
	}
	shots = dedupeShotsByPath(shots)
	if len(shots) == 0 {
		return tool.Result{Success: false, Error: "snapshot capture returned no pages"}, nil
	}

	changed := make([]string, 0, len(shots))
	for _, s := range shots {
		abs, err := pp.Enforce(s.Path)
		if err != nil {
			return tool.Result{Success: false, Error: "snapshot path refused: " + err.Error()}, nil
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return tool.Result{Success: false, Error: "mkdir: " + err.Error()}, nil
		}
		tmp := abs + ".fluxrt-snap"
		if err := os.WriteFile(tmp, s.Bytes, 0o644); err != nil {
			return tool.Result{Success: false, Error: "write snapshot: " + err.Error()}, nil
		}
		if err := os.Rename(tmp, abs); err != nil {
			_ = os.Remove(tmp)
			return tool.Result{Success: false, Error: "write snapshot: " + err.Error()}, nil
		}
		changed = append(changed, abs)
	}

	readyAbs, rerr := pp.Enforce(snapshotReadyPath)
	if rerr == nil {
		stamp := fmt.Sprintf("%s %d page(s) via preview.snapshot (page_count=%d)\n",
			time.Now().UTC().Format(time.RFC3339), len(pagesToCapture), pageCount)
		_ = os.WriteFile(readyAbs, []byte(stamp), 0o644)
		workdir.NotifyFileChangePath(ctx, append([]string{readyAbs}, changed...)...)
	} else {
		workdir.NotifyFileChangePath(ctx, changed...)
	}

	primary := shots[0]
	for _, s := range shots {
		if s.Path == rel {
			primary = s
			break
		}
	}

	paths := make([]string, 0, len(shots))
	pagesOut := make([]int, 0, len(pagesToCapture))
	seenImg := map[int]bool{}
	parts := make([]tool.OutputPart, 0, len(pagesToCapture)+1)
	for _, pg := range pagesToCapture {
		pagesOut = append(pagesOut, pg)
	}
	for _, s := range shots {
		paths = append(paths, s.Path)
		if seenImg[s.Page] {
			continue
		}
		seenImg[s.Page] = true
		parts = append(parts, tool.OutputPart{
			Kind: tool.OutputImage, Bytes: s.Bytes, Mime: s.Mime, Name: filepath.Base(s.Path),
		})
	}

	summary := fmt.Sprintf(
		"Captured preview → %s (%d bytes, %s). pages=%v page_count=%d. Image(s) attached for vision.",
		rel, len(primary.Bytes), primary.Mime, pagesOut, pageCount,
	)
	parts = append([]tool.OutputPart{{Kind: tool.OutputText, Text: summary}}, parts...)

	return tool.Result{
		Success: true,
		Data: map[string]any{
			"path":       rel,
			"paths":      paths,
			"bytes":      len(primary.Bytes),
			"mime":       primary.Mime,
			"kind":       target.Kind,
			"page":       primary.Page,
			"pages":      pagesOut,
			"page_count": pageCount,
			"ready":      snapshotReadyPath,
			"summary":    summary,
		},
		Metadata:    map[string]any{"summary": summary},
		OutputParts: parts,
	}, nil
}

func validateShot(res CaptureResult) error {
	if len(res.Bytes) == 0 {
		return fmt.Errorf("snapshot capture returned an empty image")
	}
	if len(res.Bytes) > snapshotMaxBytes {
		return fmt.Errorf(
			"snapshot is %d bytes — too large for vision (max %d). Narrow the viewport or simplify the scene.",
			len(res.Bytes), snapshotMaxBytes,
		)
	}
	return nil
}

func withMime(res CaptureResult) CaptureResult {
	if res.Mime == "" {
		res.Mime = "image/png"
	}
	return res
}

func pageSnapshotPath(primary string, page int) string {
	ext := filepath.Ext(primary)
	base := strings.TrimSuffix(primary, ext)
	if ext == "" {
		ext = ".png"
	}
	return fmt.Sprintf("%s-p%d%s", base, page, ext)
}

func dedupeShotsByPath(shots []pageShot) []pageShot {
	seen := map[string]bool{}
	out := make([]pageShot, 0, len(shots))
	for _, s := range shots {
		if seen[s.Path] {
			continue
		}
		seen[s.Path] = true
		out = append(out, s)
	}
	return out
}
