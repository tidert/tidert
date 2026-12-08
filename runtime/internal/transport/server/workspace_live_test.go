package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
)

func newTestLive(rt ports.RealtimeServer, window time.Duration,
	changes func(context.Context, string) ([]sessionstore.WorkspaceChangedFile, error)) *workspaceLive {
	return &workspaceLive{
		rt:      rt,
		builder: sessionstore.NewEnvelopeBuilder("inst-test", nil),
		changes: changes,
		log:     slog.Default(),
		window:  window,
		maxWait: 3 * window,
		pend:    make(map[string]*wsPend),
	}
}

func (l *workspaceLive) pendLen() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pend)
}

func emitCount(f *fakeRealtime) int { return len(f.recordedEmits()) }

func TestWorkspaceLive_CoalescesBurst(t *testing.T) {
	rt := newFakeRealtime()
	var calls int64
	l := newTestLive(rt, 50*time.Millisecond, func(_ context.Context, _ string) ([]sessionstore.WorkspaceChangedFile, error) {
		atomic.AddInt64(&calls, 1)
		return []sessionstore.WorkspaceChangedFile{{Path: "a.txt", Status: "added"}}, nil
	})

	for i := 0; i < 100; i++ {
		l.FileChanged("root", "/wd")
	}
	if c := atomic.LoadInt64(&calls); c != 0 {
		t.Fatalf("refresh must wait for the quiet window, ran %d times early", c)
	}
	waitUntil(t, func() bool { return emitCount(rt) == 1 }, "one coalesced emit")
	if c := atomic.LoadInt64(&calls); c != 1 {
		t.Fatalf("100 writes must coalesce to 1 refresh, got %d", c)
	}

	msg := rt.recordedEmits()[0]
	if msg.Room != "session:root" || msg.Event != "event" || msg.Namespace != bridgeNamespace {
		t.Fatalf("bad routing: %+v", msg)
	}
	env, ok := msg.Data.(sessionstore.SocketEnvelope)
	if !ok {
		t.Fatalf("emit data is not a SocketEnvelope: %T", msg.Data)
	}
	if env.Type != string(sessionstore.EventWorkspaceChanges) {
		t.Fatalf("envelope type = %q", env.Type)
	}
	pl, ok := env.Payload.(*sessionstore.WorkspaceChangesPayload)
	if !ok || pl.Count != 1 || len(pl.Files) != 1 || pl.Files[0].Path != "a.txt" {
		t.Fatalf("bad payload: %#v", env.Payload)
	}
	waitUntil(t, func() bool { return l.pendLen() == 0 }, "pend map cleaned after fire")
}

func TestWorkspaceLive_ReArmsOnWriteDuringRefresh(t *testing.T) {
	rt := newFakeRealtime()
	release := make(chan struct{})
	var calls int64
	l := newTestLive(rt, 20*time.Millisecond, func(_ context.Context, _ string) ([]sessionstore.WorkspaceChangedFile, error) {
		if atomic.AddInt64(&calls, 1) == 1 {
			<-release
		}
		return nil, nil
	})

	l.FileChanged("root", "/wd")
	waitUntil(t, func() bool { return atomic.LoadInt64(&calls) == 1 }, "first refresh running")
	l.FileChanged("root", "/wd2")
	close(release)
	waitUntil(t, func() bool { return atomic.LoadInt64(&calls) == 2 }, "re-armed second refresh")
	waitUntil(t, func() bool { return l.pendLen() == 0 }, "settles clean")
}

func TestWorkspaceLive_SubAgentFoldsToRoot(t *testing.T) {
	rt := newFakeRealtime()
	l := newTestLive(rt, 20*time.Millisecond, func(context.Context, string) ([]sessionstore.WorkspaceChangedFile, error) {
		return nil, nil
	})
	l.FileChanged("root123::agent::run9", "/wd")
	l.FileChanged("root123::agent::run9::agent::run42", "/wd")
	waitUntil(t, func() bool { return emitCount(rt) >= 1 }, "emitted")
	for _, m := range rt.recordedEmits() {
		if m.Room != "session:root123" {
			t.Fatalf("sub-agent push must target the root room, got %q", m.Room)
		}
	}
}

func TestWorkspaceLive_ConcurrentNoLeak(t *testing.T) {
	rt := newFakeRealtime()
	l := newTestLive(rt, 10*time.Millisecond, func(context.Context, string) ([]sessionstore.WorkspaceChangedFile, error) {
		return nil, nil
	})
	var wg sync.WaitGroup
	for i := 0; i < 1000; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			l.FileChanged(fmt.Sprintf("s%d", i%50), "/wd")
		}(i)
	}
	wg.Wait()
	waitUntil(t, func() bool { return l.pendLen() == 0 }, "all debouncers drained")
	if emitCount(rt) < 1 {
		t.Fatal("expected at least one emit across the burst")
	}
}

func TestWorkspaceLive_NilAndEmptySafe(t *testing.T) {
	var nilLive *workspaceLive
	nilLive.FileChanged("s", "/wd")

	rt := newFakeRealtime()
	l := newTestLive(rt, 10*time.Millisecond, func(context.Context, string) ([]sessionstore.WorkspaceChangedFile, error) {
		return nil, nil
	})
	l.FileChanged("", "/wd")
	l.FileChanged("s", "")
	time.Sleep(40 * time.Millisecond)
	if emitCount(rt) != 0 {
		t.Fatalf("empty args must not emit, got %d", emitCount(rt))
	}
	if l.pendLen() != 0 {
		t.Fatalf("empty args must not register pend state, got %d", l.pendLen())
	}
}

func TestWorkspaceLive_ChangesErrorNoEmit(t *testing.T) {
	rt := newFakeRealtime()
	l := newTestLive(rt, 10*time.Millisecond, func(context.Context, string) ([]sessionstore.WorkspaceChangedFile, error) {
		return nil, errors.New("boom")
	})
	l.FileChanged("root", "/wd")
	waitUntil(t, func() bool { return l.pendLen() == 0 }, "cleaned after error")
	if emitCount(rt) != 0 {
		t.Fatalf("errored refresh must not emit, got %d", emitCount(rt))
	}
}
