package clientpage

import (
	"sync"
	"time"
)

// The registry is how a tool finds the page a visitor has open.
//
// Modules cannot ask the daemon for a service — ProvidesServices is only
// metadata — so this follows the same shape as eventemitter: a package both
// sides already import. The server attaches a driver when an embedded page
// announces itself, the browser module looks one up before falling back to
// driving Chrome itself.
var registry struct {
	mu      sync.RWMutex
	drivers map[string]*Driver
}

func init() { registry.drivers = map[string]*Driver{} }

// Attach binds a visitor's page to a session.
//
// Replacing an existing driver releases the old one first: a visitor who
// reloads gets a new page and a new socket, and the agent waiting on the
// previous one must be told rather than left hanging on a page that is gone.
func Attach(sessionID string, d *Driver) {
	if sessionID == "" || d == nil {
		return
	}
	registry.mu.Lock()
	old := registry.drivers[sessionID]
	registry.drivers[sessionID] = d
	registry.mu.Unlock()
	if old != nil && old != d {
		old.Close()
	}
}

// Detach removes the page, releasing anything still waiting on it.
func Detach(sessionID string) {
	registry.mu.Lock()
	d := registry.drivers[sessionID]
	delete(registry.drivers, sessionID)
	registry.mu.Unlock()
	if d != nil {
		d.Close()
	}
}

// For returns the page attached to a session, or nil.
//
// nil is the ordinary case, not an error: most sessions are a chat in TideRT
// with no host page at all, and a tool that finds nothing here simply drives
// the daemon's own browser instead.
func For(sessionID string) *Driver {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	return registry.drivers[sessionID]
}

// Deliver routes an answer to whichever session it belongs to. Reports whether
// anyone was waiting — false means the call had already timed out, or the
// session is not one that has a page.
func Deliver(sessionID string, resp Response) bool {
	d := For(sessionID)
	if d == nil {
		return false
	}
	return d.Deliver(resp)
}

// Sessions is how many pages are currently attached, for diagnostics and to
// notice a leak.
func Sessions() int {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	return len(registry.drivers)
}

// DefaultTimeout is how long a tool waits for a visitor's page.
//
// Short on purpose. There is a human watching: an agent that hangs for a
// minute on a click has already lost them, and a page that closed will never
// answer at all.
const DefaultTimeout = 10 * time.Second
