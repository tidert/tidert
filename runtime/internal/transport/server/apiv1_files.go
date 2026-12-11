package server

import (
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidert/tidert/runtime/internal/application/workdir"
)

const (
	v1FilesMax       = 500
	v1FileDepthMax   = 8
	v1FileContentMax = 200 * 1024
)

var v1SkippedDirs = map[string]bool{"node_modules": true, "__pycache__": true, "venv": true, ".venv": true}

type v1File struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	Type       string `json:"type"`
	ModifiedAt string `json:"modified_at"`
}

func v1FileType(name string) string {
	if t := mime.TypeByExtension(filepath.Ext(name)); t != "" {
		return strings.SplitN(t, ";", 2)[0]
	}
	return "application/octet-stream"
}

func (d *Daemon) v1ConversationFiles(w http.ResponseWriter, r *http.Request) {
	sid, _, ok := d.v1Conversation(w, r)
	if !ok {
		return
	}
	wd := d.sessionFolder(sid)
	files := []v1File{}
	truncated := false
	if wd != "" {
		_ = filepath.WalkDir(wd, func(abs string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, rerr := filepath.Rel(wd, abs)
			if rerr != nil || rel == "." {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if e.IsDir() {
				if strings.HasPrefix(e.Name(), ".") || v1SkippedDirs[e.Name()] || strings.Count(rel, "/") >= v1FileDepthMax {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(e.Name(), ".") || isShadowRel(rel) || !e.Type().IsRegular() {
				return nil
			}
			if len(files) >= v1FilesMax {
				truncated = true
				return filepath.SkipAll
			}
			info, ierr := e.Info()
			if ierr != nil {
				return nil
			}
			files = append(files, v1File{Path: rel, Size: info.Size(), Type: v1FileType(rel), ModifiedAt: info.ModTime().UTC().Format(time.RFC3339)})
			return nil
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModifiedAt > files[j].ModifiedAt })
	v1OK(w, http.StatusOK, map[string]any{"conversation": v1PublicID(sid), "files": files, "truncated": truncated})
}

func (d *Daemon) v1ConversationFile(w http.ResponseWriter, r *http.Request, rel string) (sid, app, abs string, info os.FileInfo, ok bool) {
	sid, app, ok = d.v1Conversation(w, r)
	if !ok {
		return
	}
	ok = false
	rel = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	notFound := v1Problem{Status: http.StatusNotFound, Code: "file_not_found", Message: "no file with this path in this conversation"}
	if rel == "" || len(rel) > 1024 || strings.ContainsRune(rel, 0) || isShadowRel(rel) {
		v1Fail(w, r, notFound)
		return
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			v1Fail(w, r, notFound)
			return
		}
	}
	wd := d.sessionFolder(sid)
	if wd == "" {
		v1Fail(w, r, notFound)
		return
	}
	var err error
	if abs, err = workdir.NewPolicy(workdir.Options{Root: wd}).Enforce(rel); err != nil {
		v1Fail(w, r, notFound)
		return
	}
	if info, err = os.Stat(abs); err != nil || !info.Mode().IsRegular() {
		v1Fail(w, r, notFound)
		return
	}
	return sid, app, abs, info, true
}

func (d *Daemon) v1ReadConversationFile(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	_, _, abs, info, ok := d.v1ConversationFile(w, r, rel)
	if !ok {
		return
	}
	if info.Size() > v1FileContentMax {
		v1Fail(w, r, v1Problem{Status: http.StatusRequestEntityTooLarge, Code: "file_too_large", Message: "this file is too large to read here; ask for a download link"})
		return
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		v1Fail(w, r, v1Problem{Status: http.StatusInternalServerError})
		return
	}
	if isBinaryContent(data) || !utf8.Valid(data) {
		v1Fail(w, r, v1Problem{Status: http.StatusUnsupportedMediaType, Code: "binary_file", Message: "this file is not text; ask for a download link"})
		return
	}
	v1OK(w, http.StatusOK, map[string]any{"path": rel, "size": info.Size(), "type": v1FileType(abs), "content": string(data)})
}

func (d *Daemon) v1ConversationFileLink(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if !v1Decode(w, r, &in) {
		return
	}
	sid, app, abs, info, ok := d.v1ConversationFile(w, r, in.Path)
	if !ok {
		return
	}
	rel, err := filepath.Rel(d.sessionFolder(sid), abs)
	if err != nil {
		v1Fail(w, r, v1Problem{Status: http.StatusInternalServerError})
		return
	}
	v1OK(w, http.StatusOK, map[string]any{
		"path": filepath.ToSlash(rel), "size": info.Size(), "type": v1FileType(abs),
		"url": d.downloadLink(app, sid, filepath.ToSlash(rel), time.Now()), "expires_in": int(downloadLinkTTL.Seconds()),
	})
}
