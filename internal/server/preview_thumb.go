package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Project preview thumbnails, produced server-side WITHOUT ever loading the
// runtime daemon: the render itself runs in the workerised `web` module (go-rod
// headless Chromium) — the daemon only fires an off-hot-path, bounded,
// drop-on-full bus.Call and writes the resulting JPEG to disk. A stale or
// missing thumbnail simply falls back to the client's generated cover, so every
// failure path here is a silent no-op — a thumbnail is never worth blocking or
// slowing anything for.

const (
	thumbMaxConcurrent = 2                // at most N renders in flight, daemon-wide
	thumbQueueSize     = 512              // bounded backlog; drop past this, never block
	thumbCallTimeout   = 40 * time.Second // hard ceiling per capture (pdf render + fetch)
	embedSettleMs      = 4500             // embedded canvas apps fetch+paint+fit async → wait longer
)

type thumbJob struct{ appID, sid, target, kind string }

// thumbCh lazily starts the background drain: a bounded queue served by a fixed
// pool of workers. This caps concurrent renders daemon-wide AND guarantees the
// whole backlog eventually drains (a large gallery no longer drops most of its
// captures) — while every enqueue stays strictly non-blocking.
func (d *Daemon) thumbCh() chan thumbJob {
	d.thumbQueueOnce.Do(func() {
		d.thumbQueue = make(chan thumbJob, thumbQueueSize)
		for i := 0; i < thumbMaxConcurrent; i++ {
			go d.thumbWorker()
		}
	})
	return d.thumbQueue
}

func (d *Daemon) thumbWorker() {
	for job := range d.thumbQueue {
		d.captureThumb(job.appID, job.sid, job.target, job.kind)
		d.thumbInflight.Delete(job.appID + "|" + job.sid)
	}
}

// enqueueThumb schedules a capture of a session's BUILT preview (served through
// the token-authed preview/serve route). See enqueueThumbTarget for the details.
func (d *Daemon) enqueueThumb(appID, sid, entry, kind, sig string) {
	if entry == "" {
		return
	}
	d.enqueueThumbTarget(appID, sid, d.previewServeURL(appID, sid, entry), kind, sig)
}

// previewServeURL is the token-authed URL a headless capture loads to serve a
// workdir file (a built index.html, a PDF, …) for a session. _capture=1 keeps
// the driving shim off: a capture must never pick up the agent's commands
// meant for the preview the person is looking at.
func (d *Daemon) previewServeURL(appID, sid, entry string) string {
	return fmt.Sprintf("%s/api/apps/%s/sessions/%s/preview/serve/%s?t=%s&_capture=1",
		d.previewBaseURL(), appID, sid, escapePreviewPath(entry), d.previewToken(appID, sid))
}

// webStaticThumbURL is the URL that loads an embedded app's static shell for a
// session — the shell then fetches the session's workdir doc and renders it.
// Carries both param spellings the SDK accepts (session/t and session_id/token).
func (d *Daemon) webStaticThumbURL(appID, sid string) string {
	tok := d.previewToken(appID, sid)
	q := url.Values{}
	q.Set("app", appID)
	q.Set("session", sid)
	q.Set("t", tok)
	q.Set("session_id", sid)
	q.Set("token", tok)
	q.Set("locale", "en")
	q.Set("theme", "light")
	q.Set("thumbnail", "1") // ask the app to render clean, fit-to-view (SDK primitive)
	q.Set("_capture", "1")
	return fmt.Sprintf("%s/api/apps/%s/web-static/?%s", d.previewBaseURL(), appID, q.Encode())
}

func (d *Daemon) appHasWebStatic(appID string) bool {
	if appID == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(d.cfg.Apps.Root, appID, "web", "dist", "index.html"))
	return err == nil
}

// resolveNonHTMLTarget picks a capture target for a session that has no built web
// output: a PDF page (LaTeX/exported docs), else an embedded-app render (the app
// shell loading this session's workdir doc). Returns kind "pdf"|"embed" and a
// change signature so a rebuilt/edited doc re-captures. Empty when nothing fits.
func (d *Daemon) resolveNonHTMLTarget(appID, sid, wd string) (target, kind, sig string) {
	if e := resolvePdfEntry(wd); e != "" {
		sig = "pdf|" + e
		if fi, err := os.Stat(filepath.Join(wd, e)); err == nil {
			sig = fmt.Sprintf("pdf|%s|%d", e, fi.ModTime().UnixNano())
		}
		return d.previewServeURL(appID, sid, e), "pdf", sig
	}
	if d.appHasWebStatic(appID) {
		if name, mt, ok := newestWorkdirDoc(wd); ok {
			return d.webStaticThumbURL(appID, sid), "embed", fmt.Sprintf("embed|%s|%d", name, mt)
		}
	}
	return "", "", ""
}

// newestWorkdirDoc returns the most-recently-modified top-level document file in
// a workdir (the embedded apps store their doc at the root: scene.excalidraw,
// workbook.univer.json…). ok is false for an empty workdir,
// so a blank session gets no thumbnail.
func newestWorkdirDoc(wd string) (name string, mtimeNano int64, ok bool) {
	entries, err := os.ReadDir(wd)
	if err != nil {
		return "", 0, false
	}
	for _, de := range entries {
		if de.IsDir() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		fi, err := de.Info()
		if err != nil {
			continue
		}
		if mt := fi.ModTime().UnixNano(); mt > mtimeNano {
			name, mtimeNano, ok = de.Name(), mt, true
		}
	}
	return name, mtimeNano, ok
}

// enqueueThumbTarget schedules a capture of an arbitrary URL for (appID, sid) —
// used both for built previews and for LIVE dev-server URLs (Next.js/Vite apps
// that ship no static build). It is non-blocking BY CONSTRUCTION: it dedupes an
// in-flight capture per session and drops immediately when the backlog is full,
// so the caller never waits. The render runs in the workerised previewshot
// module, never in the daemon.
func (d *Daemon) enqueueThumbTarget(appID, sid, target, kind, sig string) {
	if d.bus == nil || appID == "" || sid == "" || target == "" {
		return
	}
	key := appID + "|" + sid
	if _, busy := d.thumbInflight.LoadOrStore(key, sig); busy {
		return // a capture for this session is already queued/running
	}
	select {
	case d.thumbCh() <- thumbJob{appID: appID, sid: sid, target: target, kind: kind}:
	default:
		d.thumbInflight.Delete(key) // backlog full → drop, never block
	}
}

// captureThumb drives the render in the worker and persists the JPEG atomically.
func (d *Daemon) captureThumb(appID, sid, target, kind string) {
	if kind == "" {
		kind = "html"
	}
	payload := map[string]any{"url": target, "kind": kind}
	if kind == "embed" {
		payload["settle_ms"] = embedSettleMs
	}
	params, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), thumbCallTimeout)
	defer cancel()

	res, err := d.bus.Call(ctx, "previewshot", "screenshot", params)
	if err != nil || !res.Success {
		reason := res.Error
		if err != nil {
			reason = err.Error()
		}
		d.logger.Warn("preview thumb: capture failed", "app", appID, "sid", sid, "err", reason)
		return
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		d.logger.Warn("preview thumb: unexpected result shape", "app", appID, "sid", sid)
		return
	}
	img, _ := data["image"].(string)
	raw, ok := decodeDataURLBytes(img)
	if !ok {
		d.logger.Warn("preview thumb: empty/undecodable image", "app", appID, "sid", sid)
		return
	}

	p := d.thumbPath(appID, sid)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", p, time.Now().UnixNano())
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return
	}
	d.logger.Info("preview thumb: captured", "app", appID, "sid", sid, "bytes", len(raw))
}

// maybeBackfillThumb captures a thumbnail for an EXISTING session that has none
// yet (the change-triggered path only fires on new builds). Cheap + safe: it
// stat-checks first and delegates to the non-blocking, drop-on-full enqueue.
// Covers all three preview kinds: built web output, PDF/doc, embedded-app render.
func (d *Daemon) maybeBackfillThumb(appID, sid, wd string) {
	if appID == "" || sid == "" || wd == "" {
		return
	}
	if _, err := os.Stat(d.thumbPath(appID, sid)); err == nil {
		return // already captured
	}
	if entry := resolvePreviewEntry(wd); entry != "" {
		sig := "backfill"
		if fi, err := os.Stat(filepath.Join(wd, filepath.FromSlash(entry))); err == nil {
			sig = fmt.Sprintf("%s|%d", entry, fi.ModTime().UnixNano())
		}
		d.enqueueThumb(appID, sid, entry, "html", sig)
		return
	}
	if target, kind, sig := d.resolveNonHTMLTarget(appID, sid, wd); target != "" {
		d.enqueueThumbTarget(appID, sid, target, kind, sig)
		return
	}
	// Last resort — a live dev server (Next.js/Vite: no static build, no doc).
	// Capturable only while the agent's `dev` task is up, so we shoot whenever
	// the gallery opens and one is alive; the one-shot DevServerDetected hook
	// covers the moment it first starts. Both dedupe, so they never collide.
	if d.background != nil {
		if u := d.background.LiveDevServerURL(sid); u != "" {
			d.enqueueThumbTarget(appID, sid, u, "html", "dev|"+u)
		}
	}
}

var pdfEntryCandidates = []string{"main.pdf", "output.pdf", "document.pdf", "index.pdf"}

// resolvePdfEntry returns a top-level PDF to use as the preview: a conventional
// build output name if present, otherwise the SINGLE top-level PDF (ambiguous
// when several exist — e.g. uploaded source docs — so we capture none).
func resolvePdfEntry(wd string) string {
	for _, c := range pdfEntryCandidates {
		if fi, err := os.Stat(filepath.Join(wd, c)); err == nil && !fi.IsDir() {
			return c
		}
	}
	entries, err := os.ReadDir(wd)
	if err != nil {
		return ""
	}
	found := ""
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		if strings.HasSuffix(strings.ToLower(de.Name()), ".pdf") {
			if found != "" {
				return "" // ambiguous → skip
			}
			found = de.Name()
		}
	}
	return found
}

// maybeEnqueueDocThumb refreshes the thumbnail of a session that has no built web
// output — a PDF/document, or an embedded-app render (excalidraw/univer) —
// whenever its workdir doc changes. Called from the preview-source detector; uses
// its own change key so it never collides with the html path.
func (d *Daemon) maybeEnqueueDocThumb(appID, sid, wd string) {
	if appID == "" || sid == "" || wd == "" {
		return
	}
	target, kind, sig := d.resolveNonHTMLTarget(appID, sid, wd)
	if target == "" {
		return
	}
	pk := sid + "\x00doc"
	if prev, ok := d.previewLastKey.Load(pk); ok && prev.(string) == sig {
		return
	}
	d.previewLastKey.Store(pk, sig)
	d.enqueueThumbTarget(appID, sid, target, kind, sig)
}

// enqueueDevServerThumb captures the LIVE dev server of a session (Next.js/Vite
// apps that ship no static build, e.g. "Code" projects). It is the only moment
// such an app is capturable — the server is only up while the session runs — so
// we shoot opportunistically when the daemon detects it. Deduped per dev URL so
// a restart on the same port doesn't re-shoot a still-warm server.
func (d *Daemon) enqueueDevServerThumb(sid, rawURL string) {
	if sid == "" || rawURL == "" || d.sessionStore == nil {
		return
	}
	state, err := d.sessionStore.State(sid)
	if err != nil {
		return
	}
	state.RLock()
	appID := state.AppID
	state.RUnlock()
	if appID == "" {
		return
	}
	key := "dev|" + rawURL
	pk := sid + "\x00dev"
	if prev, ok := d.previewLastKey.Load(pk); ok && prev.(string) == key {
		return
	}
	d.previewLastKey.Store(pk, key)
	d.enqueueThumbTarget(appID, sid, rawURL, "html", key)
}

func decodeDataURLBytes(s string) ([]byte, bool) {
	i := strings.Index(s, "base64,")
	if i < 0 {
		return nil, false
	}
	b, err := base64.StdEncoding.DecodeString(s[i+len("base64,"):])
	if err != nil || len(b) == 0 {
		return nil, false
	}
	return b, true
}

var thumbSegReplacer = strings.NewReplacer("/", "_", "\\", "_", "..", "_")

func thumbSeg(s string) string { return thumbSegReplacer.Replace(s) }

func (d *Daemon) thumbPath(appID, sid string) string {
	return filepath.Join(d.sessionPaths.Root, ".thumbs", thumbSeg(appID), thumbSeg(sid)+".jpg")
}

// thumbImageURL returns the served-thumbnail URL for a session, or "" when no
// thumbnail exists yet (the client then falls back to its generated cover).
func (d *Daemon) thumbImageURL(appID, sid string) string {
	if appID == "" || sid == "" {
		return ""
	}
	if fi, err := os.Stat(d.thumbPath(appID, sid)); err != nil || fi.IsDir() {
		return ""
	}
	return fmt.Sprintf("%s/api/apps/%s/sessions/%s/preview/thumb?t=%s",
		d.previewBaseURL(), appID, sid, d.previewToken(appID, sid))
}

func (d *Daemon) servePreviewThumb(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	sid := sessionIDParam(r)
	if !d.checkPreviewToken(appID, sid, r.URL.Query().Get("t")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	f, err := os.Open(d.thumbPath(appID, sid))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	mod := time.Time{}
	if fi, statErr := f.Stat(); statErr == nil {
		mod = fi.ModTime()
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "thumb.jpg", mod, f)
}
