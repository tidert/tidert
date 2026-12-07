package server

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
)

// Bundle-knowledge = the files an app SHIPS for the agent to read:
// Reference files (reference/) it greps, and Starter files copied into each
// session's workspace. These live on disk in the app bundle — a separate,
// cheaper resource than the indexed KB storage (Vectorize), so it has its own
// budget. Enforced per app.
type bundleQuota struct {
	MaxFileBytes  int64 `json:"max_file_bytes"`  // largest single reference/starter file
	MaxTotalBytes int64 `json:"max_total_bytes"` // total bundled-knowledge per app
}

var bundleQuotaUnlimited = bundleQuota{MaxFileBytes: -1, MaxTotalBytes: -1}

// bundleKnowledgePrefixes are the bundle paths this budget governs — the two
// Knowledge sections. Everything else in the bundle (app.yaml, web/dist, …) is
// out of scope here.
var bundleKnowledgePrefixes = []string{"reference/", "templates/workspace-seed/files/"}

func isBundleKnowledgePath(rel string) bool {
	rel = filepath.ToSlash(rel)
	for _, p := range bundleKnowledgePrefixes {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

func (d *Daemon) bundleQuotaFor(r *http.Request) (plan string, q bundleQuota) {
	plan, unlimited := d.planContext(r)
	if unlimited {
		return plan, bundleQuotaUnlimited
	}
	if p, ok := d.quotaPlan(plan); ok {
		return plan, bundleQuota{MaxFileBytes: p.BundleMaxFileBytes, MaxTotalBytes: p.BundleMaxTotalBytes}
	}
	return plan, bundleQuotaUnlimited
}

func (q bundleQuota) overFile(size int64) string {
	if q.MaxFileBytes > 0 && size > q.MaxFileBytes {
		return "This file is larger than allowed (" + humanBytes(q.MaxFileBytes) + " per file)."
	}
	return ""
}

func (q bundleQuota) overTotal(total int64) string {
	if q.MaxTotalBytes > 0 && total > q.MaxTotalBytes {
		return "This app's reference & starter files would exceed the limit (" + humanBytes(q.MaxTotalBytes) + "). Remove files to make room."
	}
	return ""
}

// bundleKnowledgeBytes sums the on-disk size of the bundle's knowledge files,
// optionally skipping paths that an incoming save is about to overwrite (those
// are counted from the new payload instead). Walks only the knowledge subtrees,
// never the whole bundle — cheap, off the agent loop.
func bundleKnowledgeBytes(bundleDir string, skip map[string]bool) int64 {
	var total int64
	for _, pref := range bundleKnowledgePrefixes {
		root := filepath.Join(bundleDir, filepath.FromSlash(pref))
		_ = filepath.WalkDir(root, func(path string, de fs.DirEntry, e error) error {
			if e != nil || de.IsDir() {
				return nil
			}
			rel, relErr := filepath.Rel(bundleDir, path)
			if relErr != nil {
				return nil
			}
			if skip != nil && skip[filepath.ToSlash(rel)] {
				return nil
			}
			if fi, statErr := de.Info(); statErr == nil {
				total += fi.Size()
			}
			return nil
		})
	}
	return total
}

// GET /api/builder/apps/{app_id}/knowledge-quota — plan, limits and current
// bundled-knowledge usage for the app, so a client can show
// what's left in real time.
func (d *Daemon) builderKnowledgeQuota(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	appID := chi.URLParam(r, "app_id")
	plan, q := d.bundleQuotaFor(r)
	var used int64
	if d.cfg != nil && appID != "" {
		bundle := filepath.Join(d.cfg.Apps.Root, appID)
		if _, err := os.Stat(bundle); err == nil {
			used = bundleKnowledgeBytes(bundle, nil)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"plan":   plan,
		"used":   used,
		"limits": q,
	})
}
