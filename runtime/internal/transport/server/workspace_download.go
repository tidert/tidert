package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
)

const downloadLinkTTL = 5 * time.Minute

func (d *Daemon) downloadSig(appID, sessionID, rel string, exp int64) string {
	mac := hmac.New(sha256.New, d.signingKey())
	mac.Write([]byte("download\x00" + appID + "\x00" + sessionID + "\x00" + rel + "\x00" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func (d *Daemon) downloadLink(appID, sessionID, rel string, now time.Time) string {
	exp := now.Add(downloadLinkTTL).Unix()
	return fmt.Sprintf("/api/apps/%s/sessions/%s/workspace/download/%s?exp=%d&sig=%s",
		url.PathEscape(appID), url.PathEscape(sessionID), escapePathSegments(rel), exp, d.downloadSig(appID, sessionID, rel, exp))
}

func (d *Daemon) checkDownloadSig(appID, sessionID, rel, expRaw, sig string, now time.Time) bool {
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil || sig == "" || now.Unix() > exp || time.Unix(exp, 0).Sub(now) > downloadLinkTTL {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(d.downloadSig(appID, sessionID, rel, exp)))
}

func (d *Daemon) writeDownloadLink(w http.ResponseWriter, appID, sessionID, wd, abs string) {
	rel, err := filepath.Rel(wd, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		writeError(w, http.StatusForbidden, "forbidden_path", "path escapes the workspace")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": d.downloadLink(appID, sessionID, filepath.ToSlash(rel), time.Now()), "expires_in": int(downloadLinkTTL.Seconds())})
}

func (d *Daemon) serveWorkspaceDownload(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	sid := sessionIDParam(r)
	rel := chi.URLParam(r, "*")
	if dec, derr := url.PathUnescape(rel); derr == nil {
		rel = dec
	}
	rel = strings.TrimPrefix(rel, "/")
	q := r.URL.Query()
	if rel == "" || !d.checkDownloadSig(appID, sid, rel, q.Get("exp"), q.Get("sig"), time.Now()) {
		http.Error(w, "this download link has expired, ask for the file again", http.StatusForbidden)
		return
	}
	if isShadowRel(rel) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	wd := d.sessionFolder(sid)
	if wd == "" {
		http.Error(w, "no workspace", http.StatusNotFound)
		return
	}
	abs, err := workdir.NewPolicy(workdir.Options{Root: wd}).Enforce(rel)
	if err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(abs)}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(abs), fi.ModTime(), f)
}
