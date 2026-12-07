package server

import (
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

func isHexHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (d *Daemon) uploadBlob(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	if d.appMgr != nil && !d.appVisibleGate(w, r, appID) {
		return
	}
	if d.blobStore == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "blob store not wired")
		return
	}
	mime := r.Header.Get("Content-Type")
	if mime == "" {
		mime = "application/octet-stream"
	}
	body := http.MaxBytesReader(w, r.Body, 32<<20)
	ref, err := d.blobStore.Put(r.Context(), mime, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "blob_put_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, ref)
}

func (d *Daemon) getBlob(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	if d.appMgr != nil && !d.appVisibleGate(w, r, appID) {
		return
	}
	if d.blobStore == nil {
		writeError(w, http.StatusServiceUnavailable, "blobstore_unavailable", "blob store not wired")
		return
	}
	hash := chi.URLParam(r, "hash")
	if !isHexHash(hash) {
		writeError(w, http.StatusBadRequest, "bad_hash", "invalid blob hash")
		return
	}
	mime := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, r.URL.Query().Get("mime"))
	mime = safeBlobMime(mime)
	// Read from the object store directly; an SVG stays here, served under its sandbox.
	if !strings.HasPrefix(mime, "image/svg+xml") {
		disposition := "inline"
		if mime == "application/octet-stream" {
			disposition = "attachment"
		}
		if signed := d.blobStore.SignedURL(r.Context(), hash, mime, disposition, mediaSignedTTL); signed != "" {
			w.Header().Set("Cache-Control", "private, no-store")
			http.Redirect(w, r, signed, http.StatusFound)
			return
		}
	}
	rc, err := d.blobStore.Get(r.Context(), hash)
	if err != nil {
		writeError(w, http.StatusNotFound, "blob_not_found", err.Error())
		return
	}
	defer rc.Close()
	if mime == "application/octet-stream" {
		w.Header().Set("Content-Disposition", "attachment")
	}
	if strings.HasPrefix(mime, "image/svg+xml") {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

func safeBlobMime(mime string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	base, _, _ := strings.Cut(m, ";")
	base = strings.TrimSpace(base)
	switch {
	case strings.HasPrefix(base, "image/"), strings.HasPrefix(base, "audio/"), strings.HasPrefix(base, "video/"),
		base == "application/pdf", base == "text/plain", base == "text/csv", base == "application/json":
		return m
	}
	return "application/octet-stream"
}
