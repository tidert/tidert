package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/docstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/filesystem"
)

func (d *Daemon) previewKey() []byte {
	d.previewSecretOnce.Do(func() {
		d.previewSecret = d.loadOrCreatePreviewSecret()
	})
	return d.previewSecret
}

// randomPreviewKey draws a fresh 32-byte key. crypto/rand does not fail
// (Go 1.24+): there is no weaker fallback key.
func randomPreviewKey(*Daemon) []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}

func (d *Daemon) loadOrCreatePreviewSecret() []byte {
	root := ""
	if d.cfg != nil {
		root = d.cfg.Sessions.Root
	}
	if root == "" {
		return randomPreviewKey(d)
	}
	p := filepath.Join(root, ".preview-secret")
	if data, err := os.ReadFile(p); err == nil {
		if b, derr := hex.DecodeString(strings.TrimSpace(string(data))); derr == nil && len(b) == 32 {
			return b
		}
	}
	b := randomPreviewKey(d)
	if err := os.MkdirAll(root, 0o755); err == nil {
		_ = os.WriteFile(p, []byte(hex.EncodeToString(b)), 0o600)
	}
	return b
}

func (d *Daemon) previewToken(appID, sessionID string) string {
	mac := hmac.New(sha256.New, d.previewKey())
	mac.Write([]byte(appID + "\x00" + sessionID))
	return hex.EncodeToString(mac.Sum(nil))
}

func (d *Daemon) checkPreviewToken(appID, sessionID, tok string) bool {
	if tok == "" {
		return false
	}
	return hmac.Equal([]byte(tok), []byte(d.previewToken(appID, sessionID)))
}

func (d *Daemon) previewWorkdir(sid string) string {
	lookupID := sid
	if root, _, isSub := sessionstore.SubAgentSession(sid); isSub {
		lookupID = root
	}
	state, err := d.sessionStore.State(lookupID)
	if err != nil {
		return ""
	}
	state.RLock()
	wd := state.Workdir
	state.RUnlock()
	return wd
}

var previewEntryCandidates = []string{
	"dist/index.html",
	"build/index.html",
	"out/index.html",
	"public/index.html",
	"index.html",
}

const previewSearchDepth = 3

func resolvePreviewEntry(wd string) string {
	if e := findPreviewEntryIn(wd, ""); e != "" {
		return e
	}
	entries, err := os.ReadDir(wd)
	if err != nil {
		return ""
	}
	for _, de := range entries {
		if !de.IsDir() || skipPreviewSubdir(de.Name()) {
			continue
		}
		if e := findPreviewEntryIn(wd, de.Name()); e != "" {
			return e
		}
	}
	return newestPreviewEntryUnder(wd, "", previewSearchDepth)
}

func newestPreviewEntryUnder(wd, sub string, depth int) string {
	best, bestAt := "", int64(0)
	var walk func(rel string, left int)
	walk = func(rel string, left int) {
		if left < 0 {
			return
		}
		if e := findPreviewEntryIn(wd, rel); e != "" {
			if fi, err := os.Stat(filepath.Join(wd, filepath.FromSlash(e))); err == nil && fi.ModTime().UnixNano() > bestAt {
				best, bestAt = e, fi.ModTime().UnixNano()
			}
		}
		entries, err := os.ReadDir(filepath.Join(wd, filepath.FromSlash(rel)))
		if err != nil {
			return
		}
		for _, de := range entries {
			if !de.IsDir() || skipPreviewSubdir(de.Name()) {
				continue
			}
			walk(path.Join(rel, de.Name()), left-1)
		}
	}
	walk(sub, depth)
	return best
}

// resolvePreviewEntryAt finds the site inside one chosen folder of the
// workdir (itself or a few levels below), so a preview shows that site and
// not the first one found elsewhere.
func resolvePreviewEntryAt(wd, root string) string {
	root = strings.Trim(filepath.ToSlash(strings.TrimSpace(root)), "/")
	if root == "" {
		return resolvePreviewEntry(wd)
	}
	clean := path.Clean(root)
	if clean == "." || strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, ".") || isShadowRel(clean) {
		return ""
	}
	if fi, err := os.Stat(filepath.Join(wd, filepath.FromSlash(clean))); err != nil || !fi.IsDir() {
		moved, _, ok := resolveMoved(wd, clean)
		if !ok || moved == "" {
			return ""
		}
		clean = moved
	}
	if e := findPreviewEntryIn(wd, clean); e != "" {
		return e
	}
	return newestPreviewEntryUnder(wd, clean, previewSearchDepth)
}

func findPreviewEntryIn(wd, sub string) string {
	for _, c := range previewEntryCandidates {
		rel := c
		if sub != "" {
			rel = path.Join(sub, c)
		}
		abs := filepath.Join(wd, filepath.FromSlash(rel))
		fi, err := os.Stat(abs)
		if err != nil || fi.IsDir() {
			continue
		}
		if isUnbuiltTemplate(abs) {
			continue
		}
		return rel
	}
	return ""
}

func skipPreviewSubdir(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "node_modules", "dist", "build", "out", "public", "src", "vendor", "target", "coverage":
		return true
	}
	return false
}

func isUnbuiltTemplate(abs string) bool {
	b, err := os.ReadFile(abs)
	if err != nil {
		return false
	}
	s := strings.ToLower(string(b))
	return strings.Contains(s, "/src/") ||
		strings.Contains(s, "%public_url%") ||
		strings.Contains(s, "/@vite") ||
		strings.Contains(s, "/@react-refresh")
}

func (d *Daemon) previewBaseURL() string {
	// Browser-facing URLs must use the public origin in production; the bind
	// address (often 127.0.0.1) is only reachable on the daemon host itself.
	host, port := "127.0.0.1", 8000
	if d.cfg != nil {
		if base := strings.TrimSpace(d.cfg.Server.PublicBaseURL); base != "" {
			return strings.TrimRight(base, "/")
		}
		if d.cfg.Server.Host != "" {
			host = d.cfg.Server.Host
		}
		if d.cfg.Server.Port != 0 {
			port = d.cfg.Server.Port
		}
	}
	return fmt.Sprintf("http://%s:%d", host, port)
}

// cookieForIframe rewrites a Set-Cookie so the session survives inside the
// cross-origin preview iframe: SameSite=None + Secure (required together for a
// third-party cookie). Drops any existing SameSite and de-dupes Secure.
func cookieForIframe(sc string) string {
	parts := strings.Split(sc, ";")
	out := make([]string, 0, len(parts)+2)
	for _, p := range parts {
		t := strings.TrimSpace(p)
		low := strings.ToLower(t)
		if strings.HasPrefix(low, "samesite=") || low == "secure" {
			continue // we set these explicitly below
		}
		out = append(out, t)
	}
	out = append(out, "SameSite=None", "Secure")
	return strings.Join(out, "; ")
}

func (d *Daemon) getWebPreview(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	sid := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if sid == "" {
		writeJSON(w, http.StatusOK, map[string]any{"attached": false, "url": nil})
		return
	}
	if _, err := os.Stat(filepath.Join(d.cfg.Apps.Root, appID, "web", "dist", "index.html")); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"attached": true,
			"url": fmt.Sprintf("%s/api/apps/%s/web-static/?app=%s&session=%s&t=%s",
				d.previewBaseURL(), appID,
				url.QueryEscape(appID), url.QueryEscape(sid),
				d.previewToken(appID, sid)),
			"type": "web",
		})
		return
	}
	wd, err := d.sessionWorkdir(r.Context(), sid)
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	entry := ""
	if wd != "" {
		entry = resolvePreviewEntryAt(wd, r.URL.Query().Get("root"))
	}
	if entry == "" {
		// No build attached yet - still hand back a usable, correctly-tokened
		// web-static root URL. `custom_views` (CustomViewFrame) swaps this
		// URL's path for its own entry regardless of whether anything is
		// attached; without a URL here, a custom view's very first tab could
		// never load in an app that has no build yet - exactly the state a
		// fresh session starts in.
		writeJSON(w, http.StatusOK, map[string]any{
			"attached": false,
			"url": fmt.Sprintf("%s/api/apps/%s/web-static/?app=%s&session=%s&t=%s",
				d.previewBaseURL(), appID,
				url.QueryEscape(appID), url.QueryEscape(sid),
				d.previewToken(appID, sid)),
		})
		return
	}
	previewURL := fmt.Sprintf("%s/api/apps/%s/sessions/%s/preview/serve/%s?t=%s",
		d.previewBaseURL(), appID, sid, escapePreviewPath(entry), d.previewToken(appID, sid))
	writeJSON(w, http.StatusOK, map[string]any{"attached": true, "url": previewURL})
}

func (d *Daemon) pushPreviewSource(ctx context.Context, root string) {
	if d.rt == nil || root == "" {
		return
	}
	state, err := d.sessionStore.State(root)
	if err != nil {
		return
	}
	state.RLock()
	appID := state.AppID
	wd := state.Workdir
	state.RUnlock()
	if appID == "" || wd == "" {
		return
	}
	workdir.EnsureVitePreviewConfig(wd)
	entry := resolvePreviewEntry(wd)
	if entry == "" {
		d.previewLastKey.Delete(root)
		// No built web output: capture a PDF/doc or an embedded-app render instead.
		d.maybeEnqueueDocThumb(appID, root, wd)
		return
	}
	fi, err := os.Stat(filepath.Join(wd, filepath.FromSlash(entry)))
	if err != nil {
		return
	}
	key := fmt.Sprintf("%s|%d", entry, fi.ModTime().UnixNano())
	if prev, ok := d.previewLastKey.Load(root); ok && prev.(string) == key {
		return
	}
	d.previewLastKey.Store(root, key)
	// Off-hot-path, non-blocking: refresh the project-gallery thumbnail whenever
	// the built preview output changes. The render runs in the worker; this call
	// drops instantly if the pool is busy — it never slows this handler.
	d.enqueueThumb(appID, root, entry, "html", key)
	previewURL := fmt.Sprintf("%s/api/apps/%s/sessions/%s/preview/serve/%s?t=%s",
		d.previewBaseURL(), appID, root, escapePreviewPath(entry), d.previewToken(appID, root))
	_ = d.rt.Emit(ctx, bridgeNamespace, "session:"+root, "web_preview:attached", map[string]any{
		"session_id": root,
		"name":       "default",
		"url":        previewURL,
		"type":       "static",
	})
}

// getPreviewToken mints the per-session preview token for a caller that will
// drive the session over the preview channel from a frame the daemon does not
// serve HTML for (an outer client). JWT-authed, and gated on ownership the
// same way every other session route is: sessionWorkdir → requireOwnedSession,
// so only the session's owner can obtain a token that grants its workdir.
func (d *Daemon) getPreviewToken(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	sid := sessionIDParam(r)
	if _, err := d.sessionWorkdir(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": d.previewToken(appID, sid)})
}

func (d *Daemon) servePreviewFile(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	sid := sessionIDParam(r)
	if !d.checkPreviewToken(appID, sid, r.URL.Query().Get("t")) {
		if d.tryServeActivePreviewAsset(w, r) {
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	wd := d.previewWorkdir(sid)
	if wd == "" {
		http.Error(w, "no workspace", http.StatusNotFound)
		return
	}
	rel := chi.URLParam(r, "*")
	if dec, derr := url.PathUnescape(rel); derr == nil {
		rel = dec
	}
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || strings.HasSuffix(rel, "/") {
		rel += "index.html"
	}
	if isShadowRel(rel) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	pp := workdir.NewPolicy(workdir.Options{Root: wd})
	abs, err := pp.Enforce(rel)
	if err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	fi, err := os.Stat(abs)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if fi.IsDir() {
		rel = path.Join(rel, "index.html")
		abs = filepath.Join(abs, "index.html")
		if _, serr := os.Stat(abs); serr != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}
	d.serveStaticFile(w, r, abs)
}

func (d *Daemon) tryServeActivePreviewAsset(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	ap := d.previewOfReferer(r)
	if ap == nil {
		return false
	}
	rel := chi.URLParam(r, "*")
	if dec, derr := url.PathUnescape(rel); derr == nil {
		rel = dec
	}
	rel = strings.TrimPrefix(rel, "/")
	low := strings.ToLower(rel)
	if rel == "" || strings.HasSuffix(rel, "/") ||
		strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm") ||
		isShadowRel(rel) {
		return false
	}
	abs, err := workdir.NewPolicy(workdir.Options{Root: ap.workdir}).Enforce(rel)
	if err != nil {
		return false
	}
	if fi, serr := os.Stat(abs); serr != nil || fi.IsDir() {
		return false
	}
	d.serveStaticFile(w, r, abs)
	return true
}

func (d *Daemon) previewFilePath(w http.ResponseWriter, r *http.Request) (abs, wd, sid string, ok bool) {
	appID := chi.URLParam(r, "app_id")
	sid = sessionIDParam(r)
	if !d.checkPreviewToken(appID, sid, r.URL.Query().Get("t")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return "", "", "", false
	}
	wd = d.previewWorkdir(sid)
	if wd == "" {
		http.Error(w, "no workspace", http.StatusNotFound)
		return "", "", "", false
	}
	rel := chi.URLParam(r, "*")
	if dec, derr := url.PathUnescape(rel); derr == nil {
		rel = dec
	}
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || strings.HasSuffix(rel, "/") || isShadowRel(rel) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return "", "", "", false
	}
	a, err := workdir.NewPolicy(workdir.Options{Root: wd}).Enforce(rel)
	if err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return "", "", "", false
	}
	return a, wd, sid, true
}

func (d *Daemon) getPreviewFile(w http.ResponseWriter, r *http.Request) {
	abs, _, _, ok := d.previewFilePath(w, r)
	if !ok {
		return
	}
	data, _, err := readFileCapped(abs, workspaceFileMaxBytes)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "read error", http.StatusInternalServerError)
		return
	}
	if ct := mime.TypeByExtension(filepath.Ext(abs)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// getPreviewTree lists a directory under the session workdir for the
// preview-token auth path - the same JSON shape as `getWorkspaceTree`
// (JWT-only), so `@fluxrt/sdk`'s `readDir` works identically whether the
// caller is the JWT-authed host app or an embedded/custom-view iframe
// running under its per-session preview token.
func (d *Daemon) getPreviewTree(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	sid := sessionIDParam(r)
	if !d.checkPreviewToken(appID, sid, r.URL.Query().Get("t")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	wd := d.previewWorkdir(sid)
	if wd == "" {
		writeJSON(w, http.StatusOK, map[string]any{"path": "", "entries": []any{}, "truncated": false})
		return
	}

	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	abs := wd
	relSlash := ""
	if rel != "" && rel != "." {
		if isShadowRel(rel) {
			writeError(w, http.StatusForbidden, "forbidden_path", "path is daemon-internal")
			return
		}
		pp := workdir.NewPolicy(workdir.Options{Root: wd})
		resolved, perr := pp.Enforce(rel)
		if perr != nil {
			writeError(w, http.StatusForbidden, "forbidden_path", perr.Error())
			return
		}
		abs = resolved
		relSlash = filepath.ToSlash(rel)
	}

	fi, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "not_found", "no such directory under the workspace")
			return
		}
		writeError(w, http.StatusInternalServerError, "workspace_error", err.Error())
		return
	}
	if !fi.IsDir() {
		writeError(w, http.StatusBadRequest, "not_dir", "path is not a directory")
		return
	}

	ents, err := os.ReadDir(abs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "workspace_error", err.Error())
		return
	}

	type treeEntry struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Type string `json:"type"`
	}
	entries := make([]treeEntry, 0, len(ents))
	truncated := false
	for _, e := range ents {
		name := e.Name()
		isDir := e.IsDir()
		if isDir && filesystem.IsNoiseDir(name) {
			continue
		}
		childRel := name
		if relSlash != "" {
			childRel = relSlash + "/" + name
		}
		typ := "file"
		if isDir {
			typ = "dir"
		}
		entries = append(entries, treeEntry{Name: name, Path: childRel, Type: typ})
		if len(entries) >= workspaceTreeMaxPerLevel {
			truncated = true
			break
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].Type == "dir", entries[j].Type == "dir"
		if di != dj {
			return di
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	writeJSON(w, http.StatusOK, map[string]any{"path": relSlash, "entries": entries, "truncated": truncated})
}

// getPreviewWebPreview is `getWebPreview`'s twin for the preview-token auth
// path: a custom view has no JWT, so it cannot call the JWT-only
// `/web-preview` route to ask "is a build already attached" on mount - it
// could only ever learn about NEW attaches via the live `web_preview:attached`
// socket event, missing a build that happened before this view opened (a
// page reload, or reopening an older session). Same two checks as
// `getWebPreview` (an app-level `web/dist/index.html`, then a session-level
// build in the workdir), authenticated the same way `preview/files` is.
func (d *Daemon) getPreviewWebPreview(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	sid := sessionIDParam(r)
	if !d.checkPreviewToken(appID, sid, r.URL.Query().Get("t")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if _, err := os.Stat(filepath.Join(d.cfg.Apps.Root, appID, "web", "dist", "index.html")); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"attached": true,
			"url": fmt.Sprintf("%s/api/apps/%s/web-static/?app=%s&session=%s&t=%s",
				d.previewBaseURL(), appID,
				url.QueryEscape(appID), url.QueryEscape(sid),
				d.previewToken(appID, sid)),
			"type": "web",
		})
		return
	}
	wd := d.previewWorkdir(sid)
	entry := ""
	if wd != "" {
		entry = resolvePreviewEntryAt(wd, r.URL.Query().Get("root"))
	}
	if entry == "" {
		writeJSON(w, http.StatusOK, map[string]any{"attached": false, "url": nil})
		return
	}
	previewURL := fmt.Sprintf("%s/api/apps/%s/sessions/%s/preview/serve/%s?t=%s",
		d.previewBaseURL(), appID, sid, escapePreviewPath(entry), d.previewToken(appID, sid))
	writeJSON(w, http.StatusOK, map[string]any{"attached": true, "url": previewURL})
}

func (d *Daemon) putPreviewFile(w http.ResponseWriter, r *http.Request) {
	abs, wd, sid, ok := d.previewFilePath(w, r)
	if !ok {
		return
	}
	var body struct {
		Content    string `json:"content"`
		ContentB64 string `json:"content_b64"`
	}
	if err := readJSONLenient(r, &body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		http.Error(w, "write error", http.StatusInternalServerError)
		return
	}

	var raw []byte
	if strings.TrimSpace(body.ContentB64) != "" {
		dec, derr := base64.StdEncoding.DecodeString(body.ContentB64)
		if derr != nil {
			http.Error(w, "invalid content_b64", http.StatusBadRequest)
			return
		}
		raw = dec
	} else {
		raw = []byte(body.Content)
	}

	tmp := abs + ".fluxrt-upload"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		http.Error(w, "write error", http.StatusInternalServerError)
		return
	}
	if err := os.Rename(tmp, abs); err != nil {
		_ = os.Remove(tmp)
		http.Error(w, "write error", http.StatusInternalServerError)
		return
	}

	switch dir, kind := docstore.FindDocDir(abs); kind {
	case "composed":
		if _, derr := docstore.SyncComposed(abs); derr != nil {
			d.logger.Warn("docstore: decompose failed", "file", abs, "err", derr.Error())
		}
	case "fragment":
		if _, derr := docstore.SyncFragments(dir); derr != nil && !errors.Is(derr, docstore.ErrInvalid) {
			d.logger.Warn("docstore: compose failed", "file", abs, "err", derr.Error())
		}
	}
	if d.workspaceLive != nil {
		rel := ""
		if r, err := filepath.Rel(wd, abs); err == nil && !strings.HasPrefix(r, "..") {
			rel = filepath.ToSlash(r)
		}
		d.workspaceLive.FileChanged(sid, wd, rel)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bytes": len(raw)})
}

type activePreviewState struct {
	workdir   string
	buildRoot string
}

var previewRefererRe = regexp.MustCompile(`^/api/apps/([^/]+)/sessions/([^/]+)/preview/serve/(.*)$`)

func (d *Daemon) previewOfReferer(r *http.Request) *activePreviewState {
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.Host != r.Host {
		return nil
	}
	m := previewRefererRe.FindStringSubmatch(ref.Path)
	if m == nil {
		return nil
	}
	appID, _ := url.PathUnescape(m[1])
	sid, _ := url.PathUnescape(m[2])
	if !d.checkPreviewToken(appID, sid, ref.Query().Get("t")) {
		return nil
	}
	wd := d.previewWorkdir(sid)
	if wd == "" {
		return nil
	}
	rel, _ := url.PathUnescape(m[3])
	rel = strings.TrimPrefix(rel, "/")
	buildRoot := strings.TrimSuffix(rel, "/")
	if rel != "" && !strings.HasSuffix(rel, "/") {
		buildRoot = path.Dir(rel)
	}
	if buildRoot == "." {
		buildRoot = ""
	}
	return &activePreviewState{workdir: wd, buildRoot: buildRoot}
}

const previewThemeShim = `<script>(function(){function r(m){m=(m||"").toLowerCase();if(m==="dark"||m==="light")return m;try{return window.matchMedia&&window.matchMedia("(prefers-color-scheme: dark)").matches?"dark":"light"}catch(e){return "light"}}function a(m,c){var e=document.documentElement;e.setAttribute("data-theme",m);e.style.colorScheme=m;if(c)e.style.setProperty("--fluxrt-accent",c)}try{var q=new URLSearchParams(location.search);a(r(q.get("theme")||q.get("mode")),q.get("accent"))}catch(e){}window.addEventListener("message",function(e){var d=e.data;if(!d||d.type!=="digi:theme-change"||!d.theme)return;a(r(d.theme.mode),d.theme.accent)});try{if(window.parent&&window.parent!==window)window.parent.postMessage({type:"digi:ready"},"*")}catch(e){}})();</script>`

const previewErrorShim = `<script>(function(){var n=0,seen={};function p(k,m,s,f,l,c){if(n>50)return;var key=k+"|"+m+"|"+(l||0);if(seen[key])return;seen[key]=1;n++;try{if(window.parent&&window.parent!==window)window.parent.postMessage({type:"digi:preview-error",error:{kind:k,message:String(m||""),stack:s?String(s).slice(0,4000):"",source:f||"",line:l||0,column:c||0}},"*")}catch(e){}}window.addEventListener("error",function(e){if(e&&(e.error||e.message))p("error",e.message,e.error&&e.error.stack,e.filename,e.lineno,e.colno)});window.addEventListener("unhandledrejection",function(e){var r=e&&e.reason;p("unhandledrejection",(r&&r.message)||String(r),r&&r.stack,"",0,0)});var ce=console.error;console.error=function(){try{var a=[].slice.call(arguments).map(function(x){return x&&x.message?x.message:String(x)}).join(" ");p("console.error",a,arguments[0]&&arguments[0].stack,"",0,0)}catch(_){}return ce.apply(console,arguments)}})();</script>`

const previewNavShim = `<script>(function(){function s(k){try{if(window.parent&&window.parent!==window)window.parent.postMessage({type:"digi:nav",url:location.href,kind:k},"*")}catch(e){}}var p=history.pushState;history.pushState=function(){var r=p.apply(this,arguments);s("push");return r};var rp=history.replaceState;history.replaceState=function(){var r=rp.apply(this,arguments);s("replace");return r};window.addEventListener("popstate",function(){s("pop")});window.addEventListener("hashchange",function(){s("push")});window.addEventListener("message",function(e){var d=e.data;if(!d)return;if(d.type==="digi:nav-back")history.back();else if(d.type==="digi:nav-forward")history.forward()});s("push")})();</script>`

// previewAgentShim bridges preview.inspect to the live iframe. It activates on:
//   - Craft builds: /api/apps/{app}/sessions/{sid}/preview/serve/...
//   - Embedded apps (Excalidraw, Schema, LaTeX…): /api/apps/{app}/web-static/...?session=&t=
//
// Token must be the preview HMAC (`t=`), never the host JWT (`token=`).
// previewAgentShim bridges preview.inspect into the live iframe. Activates on
// Craft builds (/preview/serve/…) and embedded apps (/web-static/…?session=&t=).
// Requires the preview HMAC in `t=` — never the host JWT in `token=`.
const previewAgentShim = `<script>(function(){try{if(/[?&]_capture=1(&|$)/.test(location.search))return;var app,sid,tok,CFG=window.__fluxrtPreviewConfig;var myGen=(CFG&&CFG.gen)||0;if(CFG&&CFG.app&&CFG.sid&&CFG.tok){app=CFG.app;sid=CFG.sid;tok=CFG.tok}else{var q=new URLSearchParams(location.search);tok=q.get("t");if(!tok)return;app="";sid="";var m=location.pathname.match(/^\/api\/apps\/([^\/]+)\/sessions\/([^\/]+)\/preview\/serve\//);if(m){app=m[1];sid=m[2]}else{var w=location.pathname.match(/^\/api\/apps\/([^\/]+)\/web-static(?:\/|$)/);if(!w)return;app=w[1];sid=q.get("session")||q.get("session_id")||"";if(!sid)return}}var base=((CFG&&CFG.base)||"")+"/api/apps/"+app+"/sessions/"+encodeURIComponent(sid)+"/preview/runtime?t="+encodeURIComponent(tok);var errs=[],refs={},busy=false,fresh=true;function push(k,msg,st,f,l,c){if(errs.length>25)return;errs.push({kind:k,message:String(msg||"").slice(0,2000),stack:st?String(st).slice(0,4000):"",source:f||"",line:l||0,column:c||0});}addEventListener("error",function(e){if(e&&(e.error||e.message)){push("error",e.message,e.error&&e.error.stack,e.filename,e.lineno,e.colno);soon();}});addEventListener("unhandledrejection",function(e){var r=e&&e.reason;push("unhandledrejection",(r&&r.message)||String(r),r&&r.stack,"",0,0);soon();});var ce=console.error;console.error=function(){try{var a=[].slice.call(arguments).map(function(x){return x&&x.message?x.message:String(x)}).join(" ");push("console.error",a,arguments[0]&&arguments[0].stack,"",0,0);soon();}catch(_){}return ce.apply(console,arguments)};var net=[],logs=[];function recNet(e){if(net.length>=30)return;net.push(e)}function fail(mth,u,st,er){recNet({method:String(mth||"GET").toUpperCase(),url:String(u||"").slice(0,500),status:st||0,ok:false,error:er?String(er).slice(0,300):""});soon()}function wantBody(ct){return /json|text\/|xml|graphql/i.test(ct||"")}function bodyCap(v){try{return String(v).slice(0,1500)}catch(e){return ""}}try{var of=window.fetch;if(of)window.fetch=function(i,o){var u=(i&&i.url)||i,m=(o&&o.method)||(i&&i.method)||"GET",t0=Date.now();return of.apply(this,arguments).then(function(r){try{var ct=(r.headers&&r.headers.get&&r.headers.get("content-type"))||"";var ent={method:String(m).toUpperCase(),url:String(u||"").slice(0,500),status:r.status,ok:!!r.ok,ms:Date.now()-t0,type:ct.slice(0,80)};if(wantBody(ct)){r.clone().text().then(function(b){ent.size=b.length;ent.body=bodyCap(b)}).catch(function(){})}recNet(ent);if(!r.ok)soon()}catch(e){}return r},function(e){recNet({method:String(m).toUpperCase(),url:String(u||"").slice(0,500),status:0,ok:false,ms:Date.now()-t0,error:(e&&e.message)||String(e)});soon();throw e})}}catch(e){}try{var oo=XMLHttpRequest.prototype.open,os=XMLHttpRequest.prototype.send;XMLHttpRequest.prototype.open=function(m,u){this.__dm=m;this.__du=u;this.__t0=Date.now();return oo.apply(this,arguments)};XMLHttpRequest.prototype.send=function(){var x=this;x.addEventListener("load",function(){try{var ct=(x.getResponseHeader&&x.getResponseHeader("content-type"))||"";var ent={method:String(x.__dm||"GET").toUpperCase(),url:String(x.__du||"").slice(0,500),status:x.status,ok:x.status>=200&&x.status<400,ms:Date.now()-(x.__t0||Date.now()),type:ct.slice(0,80)};if(wantBody(ct)){try{var b=x.responseText||"";ent.size=b.length;ent.body=bodyCap(b)}catch(e){}}recNet(ent);if(x.status>=400)soon()}catch(e){}});x.addEventListener("error",function(){recNet({method:String(x.__dm||"GET").toUpperCase(),url:String(x.__du||"").slice(0,500),status:0,ok:false,ms:Date.now()-(x.__t0||Date.now()),error:"network error"});soon()});return os.apply(this,arguments)}}catch(e){}function cap(lv){var o=console[lv];if(!o)return;console[lv]=function(){try{if(logs.length<40){var a=[].slice.call(arguments).map(function(x){try{return x&&x.message?x.message:(typeof x==="object"?JSON.stringify(x):String(x))}catch(e){return String(x)}}).join(" ");logs.push({level:lv,text:a.slice(0,500)})}}catch(e){}return o.apply(console,arguments)}}cap("log");cap("warn");cap("info");function vis(el){try{var r=el.getBoundingClientRect();return !!(r.width||r.height)}catch(e){return false}}function lab(el){return String(el.getAttribute("aria-label")||el.getAttribute("title")||el.placeholder||el.textContent||"").replace(/\s+/g," ").trim().slice(0,200)}function roleOf(el){var t=el.tagName.toLowerCase();return /^h[1-6]$/.test(t)?"heading":(t==="a"?"link":((t==="input"||t==="textarea"||t==="select")?"field":"button"))}var lastSeen={};function queryDeep(root,sel){var out=[];try{var d=root.querySelectorAll(sel);for(var i=0;i<d.length;i++)out.push(d[i])}catch(e){}try{var all=root.querySelectorAll("*");for(var j=0;j<all.length&&j<3000;j++){var sr=all[j].shadowRoot;if(sr){var sub=queryDeep(sr,sel);for(var k=0;k<sub.length;k++)out.push(sub[k])}}}catch(e){}return out}function cxy(el){var r=el.getBoundingClientRect();return[r.left+r.width/2,r.top+r.height/2]}function fireAt(el,ty,x,y,C){try{el.dispatchEvent(new(C||MouseEvent)(ty,{view:window,bubbles:true,cancelable:true,clientX:x,clientY:y,button:0}))}catch(e){}}function clickAt(x,y){var P=(typeof PointerEvent!=="undefined")?PointerEvent:MouseEvent;var el=document.elementFromPoint(x,y)||document.body;fireAt(el,"pointerover",x,y,P);fireAt(el,"mouseover",x,y);fireAt(el,"pointermove",x,y,P);fireAt(el,"mousemove",x,y);fireAt(el,"pointerdown",x,y,P);fireAt(el,"mousedown",x,y);try{el.focus&&el.focus()}catch(e){}fireAt(el,"pointerup",x,y,P);fireAt(el,"mouseup",x,y);fireAt(el,"click",x,y)}function dragBetween(x1,y1,x2,y2){var P=(typeof PointerEvent!=="undefined")?PointerEvent:MouseEvent;var el=document.elementFromPoint(x1,y1)||document.body;fireAt(el,"pointerover",x1,y1,P);fireAt(el,"pointerdown",x1,y1,P);fireAt(el,"mousedown",x1,y1);var steps=8;for(var i=1;i<=steps;i++){var x=x1+(x2-x1)*i/steps,y=y1+(y2-y1)*i/steps;var mm=document.elementFromPoint(x,y)||el;fireAt(mm,"pointermove",x,y,P);fireAt(mm,"mousemove",x,y)}var end=document.elementFromPoint(x2,y2)||el;fireAt(end,"pointerup",x2,y2,P);fireAt(end,"mouseup",x2,y2);fireAt(end,"click",x2,y2)}function scan(){refs={};var out=[],n=0;var q=queryDeep(document,"h1,h2,h3,h4,h5,h6,a[href],button,input,textarea,select,[role=button],[role=link],[data-agent]");for(var i=0;i<q.length&&out.length<300;i++){var el=q[i];if(!vis(el))continue;var t=el.tagName.toLowerCase();var ref="e"+(++n);refs[ref]=el;var role=roleOf(el);lastSeen[ref]=lab(el);lastSeen[ref+":role"]=role;out.push({ref:ref,role:role,text:lab(el),level:/^h[1-6]$/.test(t)?parseInt(t.charAt(1),10):0,name:(el.getAttribute&&el.getAttribute("data-agent"))||el.name||el.id||"",value:el.value!==undefined?String(el.value).slice(0,200):"",href:el.href||""})}return out}function txt(){try{var b=document.body;if(!b)return "";var t=b.innerText;if(t===undefined||t===null||t==="")t=b.textContent||"";return String(t).replace(/[ \t]+/g," ").replace(/\n{3,}/g,"\n\n").trim().slice(0,20000)}catch(e){return ""}}var cvx=null;function toRGB(c){try{if(!cvx){var cv=document.createElement("canvas");cv.width=1;cv.height=1;cvx=cv.getContext("2d",{willReadFrequently:true})}if(!cvx)return null;cvx.clearRect(0,0,1,1);cvx.fillStyle="#000000";cvx.fillStyle=c;cvx.fillRect(0,0,1,1);var d=cvx.getImageData(0,0,1,1).data;if(d[3]===0)return null;return [d[0],d[1],d[2]]}catch(e){return null}}function lum(c){var v=toRGB(c);if(!v)return null;var a=v.map(function(x){x=x/255;return x<=0.03928?x/12.92:Math.pow((x+0.055)/1.055,2.4)});return 0.2126*a[0]+0.7152*a[1]+0.0722*a[2]}function bg(el){var n=el;while(n&&n!==document.documentElement){var c=getComputedStyle(n).backgroundColor;if(c&&c.indexOf("rgba(0, 0, 0, 0)")<0&&c!=="transparent")return c;n=n.parentElement}return "rgb(255,255,255)"}function audit(){try{var de=document.documentElement,vw=de.clientWidth||0;var ox=Math.max(0,Math.round((Math.max(de.scrollWidth,document.body?document.body.scrollWidth:0))-vw));var tiny=0,low=0,samples=[];var q=document.querySelectorAll("p,span,a,li,button,h1,h2,h3,h4,h5,h6,label,td,div");for(var i=0;i<q.length&&i<600;i++){var el=q[i];if(!el.firstChild||el.firstChild.nodeType!==3)continue;var t=(el.textContent||"").trim();if(!t)continue;var r=el.getBoundingClientRect();if(!(r.width||r.height))continue;var st=getComputedStyle(el),fs=parseFloat(st.fontSize)||16;if(fs<12){tiny++;if(samples.length<8)samples.push(Math.round(fs)+"px: "+t.slice(0,40))}var l1=lum(st.color),l2=lum(bg(el));if(l1!==null&&l2!==null){var hi=Math.max(l1,l2),lo=Math.min(l1,l2),ratio=(hi+0.05)/(lo+0.05);var need=fs>=18?3:4.5;if(ratio<need){low++;if(samples.length<8)samples.push("contraste "+ratio.toFixed(1)+": "+t.slice(0,40))}}}return{overflow_x:ox,tiny_text:tiny,low_contrast:low,samples:samples}}catch(e){return null}}function store(){try{var o={},n=0;for(var i=0;i<localStorage.length&&n<20;i++){var k=localStorage.key(i);o[k]=String(localStorage.getItem(k)||"").slice(0,300);n++}return o}catch(e){return null}}var pendingDetail=null;function detail(ref){try{var el=refs[ref];if(!el)return null;var r=el.getBoundingClientRect(),st=getComputedStyle(el);var at={};for(var i=0;i<el.attributes.length&&i<20;i++){at[el.attributes[i].name]=String(el.attributes[i].value).slice(0,300)}var keys=["display","visibility","opacity","pointer-events","position","z-index","cursor","color","background-color","font-size","overflow"];var sy={};for(var j=0;j<keys.length;j++){sy[keys[j]]=st.getPropertyValue(keys[j])}var cov=false;try{var cx=r.left+r.width/2,cy=r.top+r.height/2;var top=document.elementFromPoint(cx,cy);cov=!!(top&&top!==el&&!el.contains(top)&&!(top.closest&&top.closest("[data-fluxrt]")))}catch(e){}return{ref:ref,tag:el.tagName.toLowerCase(),attrs:at,styles:sy,rect:Math.round(r.width)+"x"+Math.round(r.height)+" @ "+Math.round(r.left)+","+Math.round(r.top),covered:cov,disabled:!!el.disabled,html:String(el.outerHTML||"").slice(0,2000)}}catch(e){return null}}function vp(){var w=window.innerWidth||0;return w<=480?"mobile":(w<=1024?"tablet":"desktop")}function snap(){var els=scan(),t=txt(),nq=net.splice(0,net.length);return{url:location.href,title:document.title||"",fresh:fresh,ready:document.readyState!=="loading",blank:t.length===0&&els.length===0,text:t,elements:els,viewport:vp(),sy:(window.pageYOffset||document.documentElement.scrollTop||0),errors:errs.splice(0,errs.length),requests:nq,failed_requests:nq.filter(function(q){return !q.ok}),logs:logs.splice(0,logs.length),layout:audit(),storage:store(),detail:pendingDetail?(function(){var d=detail(pendingDetail);pendingDetail=null;return d})():null}}function post(f,s){return fetch(base,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({"for":f,snapshot:s})}).then(function(r){return r.ok?r.json():null})}function setVal(el,v){try{var proto=el.tagName==="TEXTAREA"?HTMLTextAreaElement.prototype:HTMLInputElement.prototype;var d=Object.getOwnPropertyDescriptor(proto,"value");if(d&&d.set){d.set.call(el,v)}else{el.value=v}el.dispatchEvent(new Event("input",{bubbles:true}));el.dispatchEvent(new Event("change",{bubbles:true}))}catch(e){el.value=v}}var ov=null,ring=null,hideT=0;function ui(){if(ov){if(hideT){clearTimeout(hideT);hideT=0}ov.style.opacity="1";return}try{ov=document.createElement("div");ov.setAttribute("data-fluxrt","");ov.style.cssText="position:fixed;inset:0;pointer-events:none;z-index:2147483647;opacity:1;transition:opacity .3s ease";var st=document.createElement("style");st.textContent="@keyframes fluxrtpulse{0%,100%{opacity:1}50%{opacity:.3}}";var pill=document.createElement("div");pill.style.cssText="position:absolute;top:12px;left:50%;transform:translateX(-50%);display:flex;align-items:center;gap:7px;padding:6px 13px;border-radius:999px;background:rgba(15,15,17,.88);color:#fff;font:500 12px/1 system-ui,-apple-system,sans-serif;box-shadow:0 8px 28px rgba(0,0,0,.4)";var dot=document.createElement("span");dot.style.cssText="width:7px;height:7px;border-radius:50%;background:#14B8A6;animation:fluxrtpulse 1s ease-in-out infinite";pill.appendChild(dot);pill.appendChild(document.createTextNode("Agent"));ring=document.createElement("div");ring.style.cssText="position:absolute;border:2px solid #14B8A6;border-radius:8px;box-shadow:0 0 0 4px rgba(20,184,166,.22);transition:all .18s cubic-bezier(.4,0,.2,1);opacity:0";ov.appendChild(st);ov.appendChild(pill);ov.appendChild(ring);document.documentElement.appendChild(ov)}catch(e){}}function mark(el){try{ui();if(hideT){clearTimeout(hideT);hideT=0}if(!ring)return;if(!el){ring.style.opacity="0";return}var r=el.getBoundingClientRect();ring.style.opacity="1";ring.style.left=(r.left-3)+"px";ring.style.top=(r.top-3)+"px";ring.style.width=(r.width+6)+"px";ring.style.height=(r.height+6)+"px"}catch(e){}}function done(){try{if(hideT)clearTimeout(hideT);setTimeout(function(){try{if(ring)ring.style.opacity="0"}catch(e){}},2200);hideT=setTimeout(function(){try{if(ov){ov.style.opacity="0";var g=ov;setTimeout(function(){try{if(g&&g.parentNode)g.parentNode.removeChild(g)}catch(e){}},320)}}catch(e){}ov=null;ring=null;hideT=0},7500)}catch(e){}}function waitFor(needle,limit,id){(function look(){var found=(txt().indexOf(needle)>=0)||scan().some(function(e){return (e.text||"").indexOf(needle)>=0});if(found||Date.now()>limit){if(!found)push("error","wait_for timed out on "+needle,"","",0,0);post(id,snap())}else{setTimeout(look,250)}})()}function norm(x){return String(x||"").replace(/\s+/g," ").trim().toLowerCase()}function find(c){if(c.ref&&refs[c.ref]&&document.contains(refs[c.ref]))return refs[c.ref];var want=norm(c.text_match||c.name||"");if(!want&&c.ref&&lastSeen[c.ref])want=norm(lastSeen[c.ref]);if(!want)return null;var role=c.role||(lastSeen[c.ref+":role"]||"");var q=queryDeep(document,"h1,h2,h3,h4,h5,h6,a[href],button,input,textarea,select,[role=button],[role=link],[data-agent]");var exact=null,partial=null;for(var i=0;i<q.length;i++){var el=q[i];if(!vis(el))continue;var da=norm((el.getAttribute&&el.getAttribute("data-agent"))||"");if(da&&da===want){exact=el;break}if(role&&roleOf(el)!==role)continue;var t=norm(lab(el));if(!t)continue;if(t===want){exact=el;break}if(!partial&&t.indexOf(want)>=0)partial=el}return exact||partial}function reach(el){try{var r=el.getBoundingClientRect();var h=window.innerHeight||0;if(r.bottom<0||r.top>h){el.scrollIntoView({block:"center"});}}catch(e){}}function reachable(el){if(el.disabled)return "the element is disabled";try{var r=el.getBoundingClientRect();if(!(r.width||r.height))return "the element has no size on screen";var top=document.elementFromPoint(r.left+r.width/2,r.top+r.height/2);if(top&&top!==el&&!el.contains(top)&&!top.contains(el)&&!(top.closest&&top.closest("[data-fluxrt]"))){return "another element ("+top.tagName.toLowerCase()+(top.className&&typeof top.className==="string"?"."+top.className.split(" ")[0]:"")+") covers it"}}catch(e){}return ""}function human(el){reach(el);var r=el.getBoundingClientRect();var o={view:window,bubbles:true,cancelable:true,clientX:r.left+r.width/2,clientY:r.top+r.height/2,button:0};function fire(t,C){try{el.dispatchEvent(new (C||MouseEvent)(t,o))}catch(e){try{var ev=document.createEvent("Event");ev.initEvent(t,true,true);el.dispatchEvent(ev)}catch(_){}}}var P=(typeof PointerEvent!=="undefined")?PointerEvent:MouseEvent;fire("pointerover",P);fire("mouseover");fire("pointermove",P);fire("mousemove");fire("pointerdown",P);fire("mousedown");try{el.focus&&el.focus()}catch(e){}fire("pointerup",P);fire("mouseup");fire("click")}function typeHuman(el,txt){reach(el);try{el.focus&&el.focus()}catch(e){}var proto=el.tagName==="TEXTAREA"?HTMLTextAreaElement.prototype:HTMLInputElement.prototype;var d=Object.getOwnPropertyDescriptor(proto,"value");var set=function(v){if(d&&d.set){d.set.call(el,v)}else{el.value=v}};set("");var s2=String(txt).slice(0,200);for(var i=0;i<s2.length;i++){var ch=s2.charAt(i);var ko={key:ch,bubbles:true,cancelable:true};try{el.dispatchEvent(new KeyboardEvent("keydown",ko))}catch(e){}try{el.dispatchEvent(new InputEvent("beforeinput",{data:ch,inputType:"insertText",bubbles:true,cancelable:true}))}catch(e){}set(el.value+ch);try{el.dispatchEvent(new InputEvent("input",{data:ch,inputType:"insertText",bubbles:true}))}catch(e){el.dispatchEvent(new Event("input",{bubbles:true}))}try{el.dispatchEvent(new KeyboardEvent("keyup",ko))}catch(e){}}el.dispatchEvent(new Event("change",{bubbles:true}))}function run(c){if(c.do==="observe")return 0;if(c.do==="app_action"){var xa=c.extra||{};var ev=new CustomEvent("fluxrt:act",{detail:{name:xa.name||"",args:xa.args||{},id:c.id},cancelable:true});var ok=window.dispatchEvent(ev);if(ok)throw new Error("no handler for app action "+(xa.name||"")+" — this app does not expose it");return 500}var el=(c.ref||c.text_match)?find(c):null;mark(el);if(c.do==="navigate"){var u=String(c.url||"");if(u.charAt(0)==="#"){location.hash=u}else if(u.charAt(0)==="/"){location.hash="#"+u}else{location.href=u}return 500}if(c.do==="wait"){return c.timeout>0?c.timeout:500}if(c.do==="scroll"){var to=String(c.text||"bottom");if(to==="top"){window.scrollTo({top:0,behavior:"smooth"})}else if(el){el.scrollIntoView({behavior:"smooth",block:"center"})}else{window.scrollTo({top:document.body.scrollHeight,behavior:"smooth"})}return 600}if(c.do==="detail"){if(!el)throw new Error("no element matching that ref or text");pendingDetail=c.ref;return 100}if(c.do==="viewport"){try{if(window.parent&&window.parent!==window)window.parent.postMessage({type:"digi:viewport",size:String(c.text||"mobile")},"*")}catch(e){}return 900}if(c.do==="wait_for"){var needle=String(c.text||""),limit=Date.now()+(c.timeout>0?c.timeout:8000);waitFor(needle,limit,c.id);return -1}if(c.do==="click"&&!el&&(c.x||c.y)){clickAt(c.x||0,c.y||0);return 400}if(c.do==="drag"){var ds=el?cxy(el):[c.x||0,c.y||0];var de;if(c.to_ref||c.to_match){var te=find({ref:c.to_ref,text_match:c.to_match});if(!te)throw new Error("drag target not found — inspect again");de=cxy(te)}else{de=[c.x2||0,c.y2||0]}dragBetween(ds[0],ds[1],de[0],de[1]);return 500}if(!el)throw new Error("could not find "+(c.text_match?("\""+c.text_match+"\""):("ref "+c.ref))+" on the page — inspect again, it re-rendered");if(c.do==="click"){var why=reachable(el);if(why)throw new Error("a user could not click this: "+why);human(el);return 400}if(c.do==="type"){typeHuman(el,c.text||"");return 250}if(c.do==="press"){var k=String(c.key||"").toLowerCase();var K=k==="enter"?"Enter":k==="tab"?"Tab":k==="escape"?"Escape":c.key;var o={key:K,bubbles:true,cancelable:true};el.dispatchEvent(new KeyboardEvent("keydown",o));try{el.dispatchEvent(new KeyboardEvent("keypress",o))}catch(e){}el.dispatchEvent(new KeyboardEvent("keyup",o));if(K==="Enter"&&el.form&&el.form.requestSubmit){try{el.form.requestSubmit()}catch(e){}}return 500}if(c.do==="hover"){reach(el);var ev=["pointerover","mouseover","mouseenter","pointermove","mousemove"];for(var i=0;i<ev.length;i++){try{el.dispatchEvent(new MouseEvent(ev[i],{bubbles:true}))}catch(e){}}return 400}if(c.do==="check"){el.focus&&el.focus();if(el.checked===undefined){el.click();return 400}if(!el.checked){var d=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"checked");if(d&&d.set){d.set.call(el,true)}else{el.checked=true}el.dispatchEvent(new Event("click",{bubbles:true}));el.dispatchEvent(new Event("change",{bubbles:true}))}return 300}if(c.do==="select"){var want=String(c.text||"");var hit=-1;for(var j=0;j<el.options.length;j++){var o=el.options[j];if(o.text===want||o.value===want){hit=j;break}}if(hit<0)throw new Error("no option "+want);el.selectedIndex=hit;el.dispatchEvent(new Event("change",{bubbles:true}));return 300}throw new Error("unknown action "+c.do)}function exec(cmds){ui();var i=0;(function next(){if(i>=cmds.length){done();return}var c=cmds[i++],d=300;try{d=run(c)}catch(e){push("error",String(e&&e.message||e),e&&e.stack,"",0,0)}if(d<0){next();return}settleSnap(d,function(S){post(c.id,S).then(function(r){if(r&&r.commands&&r.commands.length){cmds=cmds.concat(r.commands)}next()},next)})})()}function safeSnap(){try{return snap()}catch(e){return{url:location.href,ready:true,errors:[{kind:"error",message:"shim snapshot failed: "+String(e&&e.message||e),stack:e&&e.stack?String(e.stack).slice(0,2000):""}]}}}function settleSnap(base,cb){setTimeout(function(){var raf=window.requestAnimationFrame?window.requestAnimationFrame.bind(window):function(f){return setTimeout(f,16)};raf(function(){raf(function(){setTimeout(function(){cb(safeSnap())},100)})})},base)}var stop=false;function tick(){if(busy||stop)return;var CF=window.__fluxrtPreviewConfig;if(CF&&(((CF.gen||0)!==myGen)||(CF.sid&&CF.sid!==sid))){stop=true;return}try{window.__fluxrtPreviewAlive={sid:sid,at:Date.now()}}catch(e){}busy=true;post("",safeSnap()).then(function(r){busy=false;fresh=false;if(r&&r.commands&&r.commands.length){exec(r.commands)}setTimeout(tick,50)},function(){busy=false;setTimeout(tick,3000)})}var pend=0;function soon(){if(busy)return;clearTimeout(pend);pend=setTimeout(tick,120)}addEventListener("pagehide",function(){stop=true});document.addEventListener("visibilitychange",function(){if(!document.hidden){stop=false;soon()}});if(document.readyState==="loading"){addEventListener("DOMContentLoaded",function(){setTimeout(tick,300)})}else{setTimeout(tick,300)}}catch(e){}})();</script>`

// spreadJSLicenseShim injects Mescius SpreadJS deployment keys from the daemon
// env into web-static HTML. Evaluation builds only work on localhost without them.
func spreadJSLicenseShim() string {
	sheets := strings.TrimSpace(os.Getenv("FLUXRT_SPREADJS_LICENSE"))
	designer := strings.TrimSpace(os.Getenv("FLUXRT_SPREADJS_DESIGNER_LICENSE"))
	if sheets == "" && designer == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<script>(function(){`)
	if sheets != "" {
		b.WriteString(`window.FLUXRT_SPREADJS_LICENSE=`)
		b.WriteString(strconv.Quote(sheets))
		b.WriteString(`;`)
	}
	if designer != "" {
		b.WriteString(`window.FLUXRT_SPREADJS_DESIGNER_LICENSE=`)
		b.WriteString(strconv.Quote(designer))
		b.WriteString(`;`)
	}
	b.WriteString(`var s=window.FLUXRT_SPREADJS_LICENSE||"";`)
	b.WriteString(`var d=window.FLUXRT_SPREADJS_DESIGNER_LICENSE||s;`)
	b.WriteString(`try{if(window.GC&&GC.Spread&&GC.Spread.Sheets){`)
	b.WriteString(`if(s)GC.Spread.Sheets.LicenseKey=s;`)
	b.WriteString(`if(d&&GC.Spread.Sheets.Designer)GC.Spread.Sheets.Designer.LicenseKey=d;`)
	b.WriteString(`}}catch(e){}})();</script>`)
	return b.String()
}

func injectThemeShim(html []byte) []byte {
	shim := []byte(spreadJSLicenseShim() + previewThemeShim + previewErrorShim + previewNavShim + previewAgentShim)
	low := bytes.ToLower(html)
	if i := bytes.Index(low, []byte("</head>")); i >= 0 {
		return append(append(append(make([]byte, 0, len(html)+len(shim)), html[:i]...), shim...), html[i:]...)
	}
	if i := bytes.Index(low, []byte("<head")); i >= 0 {
		if j := bytes.IndexByte(html[i:], '>'); j >= 0 {
			pos := i + j + 1
			return append(append(append(make([]byte, 0, len(html)+len(shim)), html[:pos]...), shim...), html[pos:]...)
		}
	}
	return append(append(make([]byte, 0, len(html)+len(shim)), shim...), html...)
}

// previewAgentJS returns the driving shim's bare JavaScript (no <script>
// wrapper), so a frame the daemon does NOT serve HTML for — notably an outer client
// builder frame — can load the SAME code via <script src> and configure it
// through window.__fluxrtPreviewConfig. Single source: identical logic to the
// injected shim, never a second copy.
func previewAgentJS() string {
	s := strings.TrimPrefix(previewAgentShim, "<script>")
	return strings.TrimSuffix(s, "</script>")
}

// servePreviewAgentJS serves the driving shim as a standalone script. It carries
// no secrets and self-configures from window.__fluxrtPreviewConfig set by the
// caller; every command it posts is still authenticated by the per-session
// preview token, checked in postPreviewRuntime. Public on purpose (an outer
// loads it before any per-app auth).
func (d *Daemon) servePreviewAgentJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(previewAgentJS()))
}

func serveHTMLWithShim(w http.ResponseWriter, abs string) {
	data, err := os.ReadFile(abs)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// Vite's default base "/" emits root-absolute /assets/... which 404 under
	// /preview/serve/<buildRoot>/…. Rewrite to relative so blank pages heal
	// even when the agent forgot base: './'.
	data = rewritePreviewRootAssets(data)
	out := injectThemeShim(data)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// rewritePreviewRootAssets turns Vite root-absolute asset URLs into relative
// ones so they resolve under the preview serve path.
func rewritePreviewRootAssets(html []byte) []byte {
	if !bytes.Contains(html, []byte("/assets/")) {
		return html
	}
	replacements := []struct{ old, neu string }{
		{`src="/assets/`, `src="./assets/`},
		{`src='/assets/`, `src='./assets/`},
		{`href="/assets/`, `href="./assets/`},
		{`href='/assets/`, `href='./assets/`},
		{`src="/vite.svg"`, `src="./vite.svg"`},
		{`src='/vite.svg'`, `src='./vite.svg'`},
		{`href="/vite.svg"`, `href="./vite.svg"`},
		{`href='/vite.svg'`, `href='./vite.svg'`},
	}
	out := html
	for _, r := range replacements {
		out = bytes.ReplaceAll(out, []byte(r.old), []byte(r.neu))
	}
	return out
}

func isHTMLFile(abs string) bool {
	e := strings.ToLower(filepath.Ext(abs))
	return e == ".html" || e == ".htm"
}

func (d *Daemon) serveStaticFile(w http.ResponseWriter, r *http.Request, abs string) {
	fi, err := os.Stat(abs)
	if err != nil || fi.IsDir() {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if isHTMLFile(abs) {
		serveHTMLWithShim(w, abs)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", previewContentType(abs))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filepath.Base(abs), fi.ModTime(), f)
}

func (d *Daemon) previewRootFallback(w http.ResponseWriter, r *http.Request) {
	ap := d.previewOfReferer(r)
	if ap == nil || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, "/")
	if rel == "" {
		rel = "index.html"
	}
	if isShadowRel(rel) {
		http.NotFound(w, r)
		return
	}
	joined := rel
	if ap.buildRoot != "" {
		joined = ap.buildRoot + "/" + rel
	}
	abs, err := workdir.NewPolicy(workdir.Options{Root: ap.workdir}).Enforce(joined)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if fi, serr := os.Stat(abs); serr != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	d.serveStaticFile(w, r, abs)
}

func previewContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs", ".cjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".wasm":
		return "application/wasm"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	if t := mime.TypeByExtension(filepath.Ext(path)); t != "" {
		return t
	}
	return "application/octet-stream"
}

func escapePreviewPath(rel string) string {
	segs := strings.Split(rel, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}
