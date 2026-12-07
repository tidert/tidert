package server

import (
	"net/http"
	"path"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
)

func (d *Daemon) listTemplates(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	out := []map[string]any{}
	if d.appMgr != nil {
		if rt, err := d.appMgr.Get(r.Context(), appID); err == nil && rt != nil && rt.Definition != nil {
			for _, t := range rt.Definition.Templates {
				if t.ID == "" {
					continue
				}
				item := map[string]any{
					"id":          t.ID,
					"name":        t.Name,
					"description": t.Description,
				}
				if t.PreviewPath != "" {
					// Cache-bust iframe thumbnails: browsers often reuse the
					// same …/preview/ URL across app reinstalls even when
					// the HTML on disk changed (and BFF proxies can weaken
					// Cache-Control). Tie the URL to the installed app version.
					v := ""
					if rt.Definition.App.Version != "" {
						v = "?v=" + rt.Definition.App.Version
					}
					item["preview_url"] = d.previewBaseURL() + "/api/apps/" + appID + "/templates/" + t.ID + "/preview/" + v
					// Tell the client HOW to render the preview, from the
					// preview_path's kind: an IMAGE (a document/slide page render —
					// docx, pdf, pptx) shows sharp as an <img> at its real aspect;
					// an HTML file is a live web app shown in a scaled iframe.
					item["preview_kind"] = previewKindFor(t.PreviewPath)
				}
				out = append(out, item)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": out})
}

// previewKindFor classifies a template preview by its file extension so the
// client renders it right: "image" (a rendered page — png/jpg/webp — for docx,
// pdf, pptx, LaTeX) → sharp <img> at its real aspect; "web" (html) → live iframe.
func previewKindFor(previewPath string) string {
	switch strings.ToLower(path.Ext(previewPath)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif":
		return "image"
	case ".html", ".htm":
		return "web"
	default:
		return "web"
	}
}

func (d *Daemon) serveTemplatePreview(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	tplID := chi.URLParam(r, "template_id")
	if d.appMgr == nil {
		writeError(w, http.StatusNotFound, "not_found", "no app manager")
		return
	}
	rt, err := d.appMgr.Get(r.Context(), appID)
	if err != nil || rt == nil || rt.Definition == nil {
		writeError(w, http.StatusNotFound, "not_found", "app not found")
		return
	}
	var previewPath string
	for _, t := range rt.Definition.Templates {
		if t.ID == tplID {
			previewPath = t.PreviewPath
			break
		}
	}
	if previewPath == "" {
		writeError(w, http.StatusNotFound, "not_found", "template preview not found")
		return
	}
	previewPath = filepath.ToSlash(previewPath)
	distDir := path.Dir(previewPath)
	rel := strings.TrimPrefix(chi.URLParam(r, "*"), "/")
	if rel == "" {
		rel = path.Base(previewPath)
	}
	base := filepath.Clean(rt.BundleDir)
	abs := filepath.Clean(filepath.Join(base, filepath.FromSlash(distDir), filepath.FromSlash(rel)))
	if abs != base && !strings.HasPrefix(abs, base+string(filepath.Separator)) {
		writeError(w, http.StatusForbidden, "forbidden", "path escapes app bundle")
		return
	}
	d.serveStaticFile(w, r, abs)
}
