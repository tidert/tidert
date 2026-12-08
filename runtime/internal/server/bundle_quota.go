package server

import (
	"io/fs"
	"path/filepath"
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
