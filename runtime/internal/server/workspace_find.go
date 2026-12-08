package server

import (
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/filesystem"
)

const workspaceFindMax = 200

func foldName(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	return strings.ToLower(out)
}

type findHit struct {
	Name       string      `json:"name"`
	Path       string      `json:"path"`
	Type       string      `json:"type"`
	Size       int64       `json:"size,omitempty"`
	Modified   string      `json:"modified,omitempty"`
	ModifiedBy *fileAuthor `json:"modified_by,omitempty"`
}

func findInWorkdir(wd, q string) ([]findHit, bool) {
	terms := strings.Fields(foldName(q))
	if len(terms) == 0 {
		return []findHit{}, false
	}
	authors := readAuthors(wd)
	hits := []findHit{}
	truncated := false
	_ = filepath.WalkDir(wd, func(p string, e fs.DirEntry, err error) error {
		if err != nil || p == wd {
			return nil
		}
		name := e.Name()
		if e.IsDir() && (name == ".fluxrt" || filesystem.IsNoiseDir(name) || strings.HasPrefix(name, ".")) {
			return fs.SkipDir
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}
		folded := foldName(name)
		for _, t := range terms {
			if !strings.Contains(folded, t) {
				return nil
			}
		}
		rel, rerr := filepath.Rel(wd, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		h := findHit{Name: name, Path: rel, Type: "file"}
		if e.IsDir() {
			h.Type = "dir"
		}
		if info, ierr := e.Info(); ierr == nil {
			h.Modified = info.ModTime().UTC().Format(time.RFC3339)
			if !e.IsDir() {
				h.Size = info.Size()
			}
		}
		if rec, ok := authors[rel]; ok && !e.IsDir() {
			h.ModifiedBy = rec.ModifiedBy
		}
		hits = append(hits, h)
		if len(hits) >= workspaceFindMax {
			truncated = true
			return fs.SkipAll
		}
		return nil
	})
	sort.SliceStable(hits, func(i, j int) bool {
		if (hits[i].Type == "dir") != (hits[j].Type == "dir") {
			return hits[i].Type == "dir"
		}
		return hits[i].Modified > hits[j].Modified
	})
	return hits, truncated
}

func (d *Daemon) getWorkspaceFind(w http.ResponseWriter, r *http.Request) {
	wd, err := d.sessionWorkdir(r.Context(), sessionIDParam(r))
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	if wd == "" {
		writeJSON(w, http.StatusOK, map[string]any{"hits": []findHit{}, "truncated": false})
		return
	}
	hits, truncated := findInWorkdir(wd, r.URL.Query().Get("q"))
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits, "truncated": truncated})
}
