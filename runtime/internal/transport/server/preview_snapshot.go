package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/modules/preview"
)

const snapshotCallTimeout = 55 * time.Second

// wirePreviewSnapshot installs the generic agent vision backend: any app with a
// capturable preview (built HTML, PDF, or web-static embed) can call
// preview.snapshot and get snapshot.png + an inline vision image.
func (d *Daemon) wirePreviewSnapshot() {
	preview.SetSnapshotBackend(preview.SnapshotBackend{
		Resolve: d.resolvePreviewSnapshotTarget,
		Capture: d.capturePreviewSnapshot,
	})
	preview.SetBackgroundSession(d.isBackgroundSession)
}

// isBackgroundSession is true for sessions nobody watches live: a task's session
// or a channel member's session.
func (d *Daemon) isBackgroundSession(_, sessionID string) bool {
	if d.gdb == nil || sessionID == "" {
		return false
	}
	root := sessionID
	if r, _, isSub := sessionstore.SubAgentSession(sessionID); isSub {
		root = r
	}
	if f := sessionLabels.Background; f != nil && f(d, root) {
		return true
	}
	return d.isChannelMemberSession(root)
}

func (d *Daemon) resolvePreviewSnapshotTarget(appID, sessionID string) (preview.SnapshotTarget, error) {
	if appID == "" || sessionID == "" {
		return preview.SnapshotTarget{}, errors.New("app and session are required")
	}
	wd := d.previewWorkdir(sessionID)
	if wd == "" {
		return preview.SnapshotTarget{}, errors.New("session has no workdir yet")
	}

	if entry := resolvePreviewEntry(wd); entry != "" {
		return preview.SnapshotTarget{
			URL:  d.previewServeURL(appID, sessionID, entry),
			Kind: "html",
		}, nil
	}

	if e := resolvePdfEntry(wd); e != "" {
		return preview.SnapshotTarget{
			URL:  d.previewServeURL(appID, sessionID, e),
			Kind: "pdf",
		}, nil
	}

	if d.appHasWebStatic(appID) {
		settle := embedSettleMs
		if _, _, ok := newestWorkdirDoc(wd); !ok {
			// Still allow a shell shot (empty canvas) — agent may be debugging blank state.
			settle = 2000
		}
		return preview.SnapshotTarget{
			URL:      d.webStaticThumbURL(appID, sessionID),
			Kind:     "embed",
			SettleMs: settle,
		}, nil
	}

	return preview.SnapshotTarget{}, errors.New(
		"no capturable preview for this session — build the app, compile a PDF, or open an embedded preview app",
	)
}

func (d *Daemon) capturePreviewSnapshot(ctx context.Context, t preview.SnapshotTarget, format string) (preview.CaptureResult, error) {
	var out preview.CaptureResult
	if d.bus == nil {
		return out, errors.New("service bus unavailable")
	}
	if strings.TrimSpace(t.URL) == "" {
		return out, errors.New("empty snapshot URL")
	}
	kind := t.Kind
	if kind == "" {
		kind = "html"
	}
	if format == "" {
		format = "png"
	}
	shotURL := t.URL
	// Land on the live SPA route (HashRouter) instead of the home page.
	if t.Route != "" {
		shotURL += t.Route
	}
	payload := map[string]any{
		"url":    shotURL,
		"kind":   kind,
		"format": format,
	}
	// Render viewport, when set to match the live preview toggle (html/embed).
	if t.Width > 0 {
		payload["width"] = t.Width
	}
	if t.Height > 0 {
		payload["height"] = t.Height
	}
	// Reproduce the live pane's client state so the shot matches what the user
	// sees (persisted auth/cart/theme, scroll position).
	if len(t.Storage) > 0 {
		payload["storage"] = t.Storage
	}
	if t.ScrollY > 0 {
		payload["scroll_y"] = t.ScrollY
	}
	if t.SettleMs > 0 {
		payload["settle_ms"] = t.SettleMs
	} else if kind == "embed" {
		payload["settle_ms"] = embedSettleMs
	}
	if strings.EqualFold(kind, "pdf") && t.Page > 0 {
		payload["page"] = t.Page
	}
	params, err := json.Marshal(payload)
	if err != nil {
		return out, err
	}

	callCtx, cancel := context.WithTimeout(ctx, snapshotCallTimeout)
	defer cancel()
	res, err := d.bus.Call(callCtx, "previewshot", "screenshot", params)
	if err != nil {
		return out, err
	}
	if !res.Success {
		msg := res.Error
		if msg == "" {
			msg = "screenshot failed"
		}
		return out, errors.New(msg)
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		return out, errors.New("unexpected screenshot result shape")
	}
	img, _ := data["image"].(string)
	raw, ok := decodeDataURLBytes(img)
	if !ok {
		return out, errors.New("empty or undecodable screenshot")
	}
	mime, _ := data["mime"].(string)
	if mime == "" {
		if format == "png" || strings.HasPrefix(img, "data:image/png") {
			mime = "image/png"
		} else {
			mime = "image/jpeg"
		}
	}
	out.Bytes = raw
	out.Mime = mime
	out.Page = anyToInt(data["page"])
	out.PageCount = anyToInt(data["page_count"])
	if out.Page < 1 && t.Page > 0 {
		out.Page = t.Page
	}
	if out.Page < 1 {
		out.Page = 1
	}
	if out.PageCount < 1 {
		out.PageCount = 1
	}
	return out, nil
}

func anyToInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case float32:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case json.Number:
		i, _ := t.Int64()
		return int(i)
	default:
		return 0
	}
}
