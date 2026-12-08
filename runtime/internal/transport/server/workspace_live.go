package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
)

const workspaceLiveDebounce = 250 * time.Millisecond

const workspaceLiveMaxCoalesce = 750 * time.Millisecond

const workspaceChangesTimeout = 30 * time.Second

type workspaceLive struct {
	rt      ports.RealtimeServer
	builder *sessionstore.EnvelopeBuilder

	changes func(ctx context.Context, workdir string) ([]sessionstore.WorkspaceChangedFile, error)

	previewPush func(ctx context.Context, root string)

	diagnosticsPush func(ctx context.Context, root string, changed []string)
	log             *slog.Logger
	window          time.Duration
	maxWait         time.Duration

	mu   sync.Mutex
	pend map[string]*wsPend
}

type wsPend struct {
	workdir string
	timer   *time.Timer
	first   time.Time
	running bool
	again   bool
}

func (d *Daemon) newWorkspaceLive() *workspaceLive {
	if d.rt == nil || d.envelopeBuilder == nil {
		return nil
	}
	return &workspaceLive{
		rt:              d.rt,
		builder:         d.envelopeBuilder,
		changes:         d.workspaceChangedFiles,
		previewPush:     d.pushPreviewSource,
		diagnosticsPush: d.pushDiagnostics,
		log:             d.logger,
		window:          workspaceLiveDebounce,
		maxWait:         workspaceLiveMaxCoalesce,
		pend:            make(map[string]*wsPend),
	}
}

func (l *workspaceLive) FileChanged(sessionID, workdir string, paths ...string) {
	if l == nil || sessionID == "" || workdir == "" {
		return
	}
	root := sessionID
	if r, _, isSub := sessionstore.SubAgentSession(sessionID); isSub {
		root = r
	}

	l.emitPaths(root, paths)

	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if p := l.pend[root]; p != nil {
		p.workdir = workdir
		switch {
		case p.running:
			p.again = true
		case now.Sub(p.first) >= l.maxWait:
			p.timer.Reset(0)
		default:
			p.timer.Reset(l.window)
		}
		return
	}
	p := &wsPend{workdir: workdir, first: now}
	p.timer = time.AfterFunc(l.window, func() { l.fire(root) })
	l.pend[root] = p
}

func (l *workspaceLive) emitPaths(root string, paths []string) {
	if len(paths) == 0 {
		return
	}
	files := make([]sessionstore.WorkspaceChangedFile, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		files = append(files, sessionstore.WorkspaceChangedFile{Path: p, Status: "modified"})
	}
	if len(files) == 0 {
		return
	}
	ev := sessionstore.Event{
		Type:       sessionstore.EventWorkspaceChanges,
		SessionID:  root,
		TsUnixNano: time.Now().UnixNano(),
		WorkspaceChanges: &sessionstore.WorkspaceChangesPayload{
			Files: files,
			Count: len(files),
		},
	}
	env := l.builder.Build(&ev)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := l.rt.Emit(ctx, bridgeNamespace, "session:"+root, "event", env); err != nil && l.log != nil {
		l.log.Debug("workspace live emitPaths failed", "root", root, "err", err.Error())
	}
}

func (l *workspaceLive) fire(root string) {
	l.mu.Lock()
	p := l.pend[root]
	if p == nil {
		l.mu.Unlock()
		return
	}
	p.running = true
	workdir := p.workdir
	l.mu.Unlock()

	defer func() {
		if rec := recover(); rec != nil && l.log != nil {
			l.log.Warn("workspace live push panicked", "root", root, "panic", rec)
		}
		l.mu.Lock()
		p.running = false
		if p.again {
			p.again = false
			p.first = time.Now()
			p.timer.Reset(l.window)
		} else {
			delete(l.pend, root)
		}
		l.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), workspaceChangesTimeout)
	defer cancel()

	if l.previewPush != nil {
		l.previewPush(ctx, root)
	}

	files, err := l.changes(ctx, workdir)
	if err != nil {
		if l.log != nil {
			l.log.Warn("workspace live changes failed", "root", root, "err", err.Error())
		}
		return
	}

	ev := sessionstore.Event{
		Type:       sessionstore.EventWorkspaceChanges,
		SessionID:  root,
		TsUnixNano: time.Now().UnixNano(),
		WorkspaceChanges: &sessionstore.WorkspaceChangesPayload{
			Files: files,
			Count: len(files),
		},
	}
	env := l.builder.Build(&ev)
	if err := l.rt.Emit(ctx, bridgeNamespace, "session:"+root, "event", env); err != nil && l.log != nil {
		l.log.Debug("workspace live emit failed", "root", root, "err", err.Error())
	}

	if l.diagnosticsPush != nil && len(files) > 0 {
		paths := make([]string, 0, len(files))
		for _, f := range files {
			paths = append(paths, f.Path)
		}
		l.diagnosticsPush(ctx, root, paths)
	}
}

func (d *Daemon) workspaceChangedFiles(ctx context.Context, workdir string) ([]sessionstore.WorkspaceChangedFile, error) {
	data, err := d.invokeWorkspace(ctx, "changes", workdir, nil)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var out struct {
		Files []sessionstore.WorkspaceChangedFile `json:"files"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Files, nil
}
