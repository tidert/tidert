package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"gopkg.in/yaml.v3"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
)

type appCopyRequest struct {
	NewAppID string `json:"new_app_id"`
}

type appCopyResponse struct {
	OK        bool   `json:"ok"`
	AppID     string `json:"app_id"`
	SourceID  string `json:"source_app_id"`
	FileCount int    `json:"file_count"`
	Bytes     int64  `json:"bytes"`
}

var appIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

// POST /api/apps/{app_id}/copy
//
// The files never leave the daemon: an app can weigh tens of megabytes of fonts
// and built assets, and sending them to a browser only to receive them back is
// a round trip over the network for a copy between two folders side by side.
func (d *Daemon) copyApp(w http.ResponseWriter, r *http.Request) {
	if d.appMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "app manager not ready")
		return
	}

	srcID := chi.URLParam(r, "app_id")
	var req appCopyRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	newID := strings.TrimSpace(req.NewAppID)
	if !appIDPattern.MatchString(newID) {
		writeError(w, http.StatusBadRequest, "bad_request",
			"new_app_id must be lowercase letters, digits, dot, dash or underscore")
		return
	}
	if newID == srcID {
		writeError(w, http.StatusBadRequest, "bad_request", "the copy needs a different app id")
		return
	}

	src, err := d.appMgr.Get(r.Context(), srcID)
	if err != nil || src == nil {
		writeError(w, http.StatusNotFound, "not_found", "app not found")
		return
	}
	if !d.canReadAppSource(r.Context(), src.Meta) {
		writeError(w, http.StatusForbidden, "forbidden", "not your app")
		return
	}
	if strings.TrimSpace(src.BundleDir) == "" {
		writeError(w, http.StatusConflict, "no_source", "this app has no source on disk")
		return
	}
	if existing, err := d.appMgr.Get(r.Context(), newID); err == nil && existing != nil {
		writeError(w, http.StatusConflict, "already_exists", "an app already uses that id")
		return
	}

	owner := userIDOf(r.Context())
	if owner == "" || owner == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "copying requires a signed-in user")
		return
	}

	parent, err := os.MkdirTemp("", "fluxrt-app-copy-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "temp dir failed")
		return
	}
	defer os.RemoveAll(parent)

	dst := filepath.Join(parent, newID)
	count, bytes, err := copyAppTree(src.BundleDir, dst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "copy_failed", err.Error())
		return
	}
	if err := rewriteAppID(filepath.Join(dst, "app.yaml"), newID); err != nil {
		writeError(w, http.StatusInternalServerError, "copy_failed", err.Error())
		return
	}

	if d.appCompiler != nil {
		d.appCompiler.InvalidateCatalog()
	}
	app, err := d.appMgr.InstallWithOpts(r.Context(), dst, bearerToken(r), appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityDebug,
		OwnerUserID: owner,
		Origin:      appmgr.OriginStudio,
	})
	if err != nil {
		writeError(w, appMgrErrStatus(err), "copy_failed", err.Error())
		return
	}
	d.forgetApp(app.AppID)

	writeJSON(w, http.StatusOK, appCopyResponse{
		OK:        true,
		AppID:     app.AppID,
		SourceID:  srcID,
		FileCount: count,
		Bytes:     bytes,
	})
}

func copyAppTree(src, dst string) (int, int64, error) {
	var count int
	var total int64
	root := filepath.Clean(src)
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		target := filepath.Join(dst, rel)
		if e.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !e.Type().IsRegular() {
			return nil
		}
		info, statErr := e.Info()
		if statErr != nil {
			return statErr
		}
		if err := copyFile(path, target, info.Mode()); err != nil {
			return err
		}
		count++
		total += info.Size()
		return nil
	})
	return count, total, err
}

func copyFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode.Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// rewriteAppID edits the one key that makes this a different app, leaving the
// author's file otherwise untouched.
func rewriteAppID(path, newID string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Content) == 0 {
		return os.WriteFile(path, data, 0o644)
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "app" {
			continue
		}
		app := root.Content[i+1]
		for j := 0; j+1 < len(app.Content); j += 2 {
			if app.Content[j].Value == "app_id" {
				app.Content[j+1].Value = newID
				app.Content[j+1].Tag = "!!str"
			}
		}
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o644)
}
