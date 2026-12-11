// Package diskguard keeps a background-refreshed snapshot of free disk space so
// callers can refuse a heavy write (a download, a clone) before it fills the
// data volume and takes the whole daemon down with it.
//
// Hot-path contract: HasSpace / FreeBytes read a single atomic — never a
// syscall. The expensive statfs runs only in a background goroutine every few
// seconds. Disabled by default (min-free 0) so desktop/self-host are unaffected.
package diskguard

import (
	"github.com/tidert/tidert/runtime/internal/platform/safego"
	"sync"
	"sync/atomic"
	"time"
)

const pollInterval = 5 * time.Second

// Guard is a single data-volume free-space watcher.
type Guard struct {
	root      string
	minFree   int64        // refuse writes below this; 0 = disabled
	freeBytes atomic.Int64 // last sampled free space
	stop      chan struct{}
	once      sync.Once
}

// Default is the process-wide guard, configured at bootstrap and consulted by
// modules (e.g. http.download) without threading it through every call.
var Default = &Guard{}

// Configure points the default guard at root and sets the min-free threshold
// (bytes). minFreeBytes<=0 disables the check (HasSpace always true). Safe to
// call once at startup; starts the poller and takes an immediate sample.
func Configure(root string, minFreeBytes int64) { Default.configure(root, minFreeBytes) }

func (g *Guard) configure(root string, minFreeBytes int64) {
	g.root = root
	g.minFree = minFreeBytes
	if minFreeBytes <= 0 || root == "" {
		return // disabled: no poller, HasSpace stays true
	}
	g.once.Do(func() {
		g.stop = make(chan struct{})
		g.sample()
		safego.Go("diskguard.loop", func() { g.loop() })
	})
}

// FreeBytes returns the last sampled free space (0 if never sampled). Atomic
// read, safe and cheap on the hot path.
func (g *Guard) FreeBytes() int64 { return g.freeBytes.Load() }

// HasSpace reports whether a write of size bytes can proceed while keeping at
// least minFree free. Disabled guard (minFree<=0) always returns true. One
// atomic load, no syscall.
func (g *Guard) HasSpace(size int64) bool {
	if g == nil || g.minFree <= 0 {
		return true
	}
	if size < 0 {
		size = 0
	}
	return g.freeBytes.Load()-size >= g.minFree
}

// MinFree returns the configured threshold (bytes); 0 = disabled.
func (g *Guard) MinFree() int64 { return g.minFree }

// Stop ends the poller. Safe on a disabled/never-started guard.
func (g *Guard) Stop() {
	if g == nil || g.stop == nil {
		return
	}
	select {
	case <-g.stop:
	default:
		close(g.stop)
	}
}

func (g *Guard) loop() {
	t := time.NewTicker(pollInterval)
	defer t.Stop()
	for {
		select {
		case <-g.stop:
			return
		case <-t.C:
			safego.Run("diskguard.sample", g.sample)
		}
	}
}

// sample refreshes freeBytes via statfs (platform-specific). Errors leave the
// previous value in place — a transient statfs failure must not flip the guard.
func (g *Guard) sample() {
	if free, ok := statfsFree(g.root); ok {
		g.freeBytes.Store(free)
	}
}
