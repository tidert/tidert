package server

import (
	"context"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/dispatch"
)

const (
	shellScanEntries = 20000
	shellScanFiles   = 200
)

var shellScanSkip = map[string]bool{
	"node_modules": true, ".git": true, ".fluxrt": true, "dist": true, "build": true, "out": true,
	".next": true, ".vite": true, ".cache": true, "__pycache__": true, ".venv": true, "venv": true,
}

func (d *Daemon) afterToolSuccess(ctx context.Context, call runtime.ToolInvocation, moduleID, action string) string {
	if moduleID == "bash" {
		return d.shellAuthorship(ctx, call)
	}
	return d.channelFilingNudge(ctx, call, moduleID, action)
}

func (d *Daemon) shellAuthorship(ctx context.Context, call runtime.ToolInvocation) string {
	start, ok := dispatch.CallStart(ctx)
	if !ok || d.sessionStore == nil || !d.isBackgroundSession("", call.SessionID) {
		return ""
	}
	root := call.SessionID
	if r, _, isSub := sessionstore.SubAgentSession(root); isSub {
		root = r
	}
	st, err := d.sessionStore.State(root)
	if err != nil || st == nil {
		return ""
	}
	st.RLock()
	wd := st.Workdir
	st.RUnlock()
	a := d.agentAuthorOf(call.SessionID)
	if wd == "" || a == nil {
		return ""
	}
	changed := changedSince(wd, start.Add(-time.Second))
	if len(changed) == 0 {
		return ""
	}
	authorsMu.Lock()
	known := readAuthors(wd)
	authorsMu.Unlock()
	var mine, created []string
	for _, rel := range changed {
		rec := known[rel]
		if at, perr := time.Parse(time.RFC3339, rec.ModifiedAt); perr == nil && !at.Before(start.Truncate(time.Second)) {
			continue
		}
		mine = append(mine, rel)
		if rec.CreatedBy == nil {
			created = append(created, rel)
		}
	}
	if len(mine) == 0 {
		return ""
	}
	recordAuthors(wd, *a, mine...)
	d.filesWritten(root, mine)
	ch, chWd := d.memberChannelOf(ctx, call.SessionID)
	if ch == nil || chWd != wd {
		return ""
	}
	for _, rel := range created {
		if note := filingNudge(ch, wd, rel); note != "" {
			return note
		}
	}
	return ""
}

func changedSince(wd string, since time.Time) []string {
	var out []string
	seen := 0
	_ = filepath.WalkDir(wd, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if e != nil && e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		seen++
		if seen > shellScanEntries || len(out) >= shellScanFiles {
			return fs.SkipAll
		}
		if e.IsDir() {
			if p != wd && (shellScanSkip[e.Name()] || e.Type()&fs.ModeSymlink != 0) {
				return fs.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() {
			return nil
		}
		fi, ierr := e.Info()
		if ierr != nil || fi.ModTime().Before(since) {
			return nil
		}
		if rel, rerr := filepath.Rel(wd, p); rerr == nil && !isShadowRel(filepath.ToSlash(rel)) {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}
