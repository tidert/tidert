package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/identity"
	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
)

const companyFileMaxBytes = 5 << 20

func companyScopeOf(r *http.Request, userID string) string {
	if s := strings.TrimSpace(r.URL.Query().Get("scope")); s != "" {
		return s
	}
	return identity.UserScope(userID)
}

func (d *Daemon) getCompanyProfile(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	scope := companyScopeOf(r, userID)
	raw, err := store.CompanyAnswers(r.Context(), userID, scope)
	if err != nil {
		writeIdentityErr(w, err)
		return
	}
	answers := rawSheet(raw)
	if answers == nil {
		answers = json.RawMessage("{}")
	}
	writeJSON(w, http.StatusOK, map[string]any{"scope": scope, "answers": answers})
}

func (d *Daemon) patchCompanyProfile(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	var req struct {
		Answers map[string]*sheetAnswer `json:"answers"`
	}
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if code, msg, refused := d.refuseCompanyAnswers(req.Answers); refused {
		writeError(w, http.StatusBadRequest, code, msg)
		return
	}
	scope := companyScopeOf(r, userID)
	current, err := store.CompanyAnswers(r.Context(), userID, scope)
	if err != nil {
		writeIdentityErr(w, err)
		return
	}
	merged, err := mergeSheet(current, req.Answers)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_answers", err.Error())
		return
	}
	if err := store.SetCompanyAnswers(r.Context(), userID, scope, merged); err != nil {
		writeIdentityErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scope": scope, "answers": json.RawMessage(merged)})
}

var companyFileField = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)

var companyFileTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".pdf": "application/pdf"}

func companyFileExt(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "application/pdf":
		return ".pdf"
	}
	return ""
}

func (d *Daemon) uploadCompanyFile(w http.ResponseWriter, r *http.Request) {
	userID, store, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	field := chi.URLParam(r, "field")
	if !companyFileField.MatchString(field) {
		writeError(w, http.StatusBadRequest, "bad_field", "unknown field")
		return
	}
	tooLarge := func() {
		writeError(w, http.StatusRequestEntityTooLarge, "file_too_large", "the file must be a PNG, JPEG or PDF of 5 MB at most")
	}
	r.Body = http.MaxBytesReader(w, r.Body, companyFileMaxBytes+64<<10)
	if err := r.ParseMultipartForm(companyFileMaxBytes); err != nil {
		tooLarge()
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "send the file in the file field")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, companyFileMaxBytes+1))
	if err != nil || len(data) == 0 || len(data) > companyFileMaxBytes {
		tooLarge()
		return
	}
	ext := companyFileExt(data)
	if ext == "" {
		writeError(w, http.StatusUnsupportedMediaType, "file_type", "the file must be a PNG, JPEG or PDF")
		return
	}
	dir := workdir.CompanyAssetsDir("", userID)
	if dir == "" || os.MkdirAll(dir, 0o755) != nil {
		writeError(w, http.StatusInternalServerError, "file_store", "the file could not be saved")
		return
	}
	path := filepath.Join(dir, field+ext)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil || os.Rename(tmp, path) != nil {
		_ = os.Remove(tmp)
		writeError(w, http.StatusInternalServerError, "file_store", "the file could not be saved")
		return
	}
	for other := range companyFileTypes {
		if other != ext {
			_ = os.Remove(filepath.Join(dir, field+other))
		}
	}
	label := strings.TrimSpace(r.FormValue("label"))
	if label == "" {
		label = field
	}
	scope := companyScopeOf(r, userID)
	current, err := store.CompanyAnswers(r.Context(), userID, scope)
	if err != nil {
		writeIdentityErr(w, err)
		return
	}
	merged, err := mergeSheet(current, map[string]*sheetAnswer{field: {Label: label, Value: path, Text: field + ext}})
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_answers", err.Error())
		return
	}
	if err := store.SetCompanyAnswers(r.Context(), userID, scope, merged); err != nil {
		writeIdentityErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scope": scope, "path": path, "answers": json.RawMessage(merged)})
}

func (d *Daemon) getCompanyFile(w http.ResponseWriter, r *http.Request) {
	userID, _, ok := d.identityCaller(w, r)
	if !ok {
		return
	}
	field := chi.URLParam(r, "field")
	if !companyFileField.MatchString(field) {
		writeError(w, http.StatusBadRequest, "bad_field", "unknown field")
		return
	}
	dir := workdir.CompanyAssetsDir("", userID)
	for ext, ct := range companyFileTypes {
		p := filepath.Join(dir, field+ext)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "private, no-cache")
			http.ServeFile(w, r, p)
			return
		}
	}
	writeError(w, http.StatusNotFound, "no_file", "nothing uploaded yet")
}
