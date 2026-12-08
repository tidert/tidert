package server

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/workdir"
)

const (
	trashStampLayout = "20060102-150405.000000000"
	trashItemFile    = ".item"
)

func trashRoot(wd string) string {
	return filepath.Join(wd, ".fluxrt", "trash")
}

func moveToTrash(wd, rel, abs string) error {
	id := time.Now().UTC().Format(trashStampLayout)
	stamp := filepath.Join(trashRoot(wd), id)
	dest := filepath.Join(stamp, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := os.Rename(abs, dest); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stamp, trashItemFile), []byte(rel), 0o644); err != nil {
		return err
	}
	recordMove(wd, rel, trashMovePrefix+id)
	return nil
}

type trashEntry struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Type      string `json:"type"`
	Size      int64  `json:"size"`
	DeletedAt string `json:"deleted_at"`
}

func trashedRel(stamp string) string {
	if b, err := os.ReadFile(filepath.Join(stamp, trashItemFile)); err == nil {
		if rel := strings.TrimSpace(string(b)); rel != "" {
			return filepath.ToSlash(rel)
		}
	}
	rel := ""
	dir := stamp
	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return rel
		}
		var kept []os.DirEntry
		for _, e := range entries {
			if e.Name() != trashItemFile {
				kept = append(kept, e)
			}
		}
		if len(kept) != 1 {
			return rel
		}
		rel = path.Join(rel, kept[0].Name())
		if !kept[0].IsDir() {
			return rel
		}
		dir = filepath.Join(dir, kept[0].Name())
	}
}

func listTrash(wd string) []trashEntry {
	stamps, err := os.ReadDir(trashRoot(wd))
	if err != nil {
		return nil
	}
	out := make([]trashEntry, 0, len(stamps))
	for _, s := range stamps {
		if !s.IsDir() {
			continue
		}
		at, perr := time.Parse(trashStampLayout, s.Name())
		if perr != nil {
			continue
		}
		stamp := filepath.Join(trashRoot(wd), s.Name())
		rel := trashedRel(stamp)
		if rel == "" {
			continue
		}
		info, serr := os.Stat(filepath.Join(stamp, filepath.FromSlash(rel)))
		if serr != nil {
			continue
		}
		e := trashEntry{ID: s.Name(), Path: rel, Type: "file", DeletedAt: at.Format(time.RFC3339)}
		if info.IsDir() {
			e.Type = "directory"
		} else {
			e.Size = info.Size()
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

func freeRestorePath(wd, rel string) string {
	if _, err := os.Stat(filepath.Join(wd, filepath.FromSlash(rel))); errors.Is(err, fs.ErrNotExist) {
		return rel
	}
	dir, base := path.Split(rel)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for n := 2; ; n++ {
		cand := dir + stem + " (" + strconv.Itoa(n) + ")" + ext
		if _, err := os.Stat(filepath.Join(wd, filepath.FromSlash(cand))); errors.Is(err, fs.ErrNotExist) {
			return cand
		}
	}
}

func onlyEmptyDirsLeft(stamp string) bool {
	clean := true
	_ = filepath.WalkDir(stamp, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			clean = false
			return fs.SkipAll
		}
		if !d.IsDir() && !(filepath.Dir(p) == stamp && d.Name() == trashItemFile) {
			clean = false
			return fs.SkipAll
		}
		return nil
	})
	return clean
}

func (d *Daemon) getWorkspaceTrash(w http.ResponseWriter, r *http.Request) {
	wd, err := d.sessionWorkdir(r.Context(), sessionIDParam(r))
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	if wd == "" {
		writeJSON(w, http.StatusOK, map[string]any{"entries": []trashEntry{}})
		return
	}
	entries := listTrash(wd)
	if entries == nil {
		entries = []trashEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (d *Daemon) postWorkspaceTrashRestore(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	wd, err := d.sessionWorkdir(r.Context(), sid)
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	if wd == "" {
		writeError(w, http.StatusBadRequest, "no_workdir", "session has no workdir")
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "id is required")
		return
	}
	if _, perr := time.Parse(trashStampLayout, req.ID); perr != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "unknown trash id")
		return
	}
	stamp := filepath.Join(trashRoot(wd), req.ID)
	rel := trashedRel(stamp)
	if rel == "" || isShadowRel(rel) {
		writeError(w, http.StatusNotFound, "not_found", "nothing to restore")
		return
	}
	src := filepath.Join(stamp, filepath.FromSlash(rel))
	if _, serr := os.Stat(src); serr != nil {
		writeError(w, http.StatusNotFound, "not_found", "nothing to restore")
		return
	}
	target := freeRestorePath(wd, rel)
	pp := workdir.NewPolicy(workdir.Options{Root: wd})
	abs, perr := pp.Enforce(target)
	if perr != nil {
		writeError(w, http.StatusForbidden, "forbidden_path", perr.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "op_failed", err.Error())
		return
	}
	if err := os.Rename(src, abs); err != nil {
		writeError(w, http.StatusInternalServerError, "op_failed", err.Error())
		return
	}
	if onlyEmptyDirsLeft(stamp) {
		_ = os.RemoveAll(stamp)
	}
	if d.workspaceLive != nil {
		d.workspaceLive.FileChanged(sid, wd, target)
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": target})
}
