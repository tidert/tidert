// Package pending suspends a caller until an answer arrives from somewhere
// else, or until it gives up.
//
// The daemon already does this for approvals: a tool asks, the human answers
// from another process entirely, and the agent resumes. Driving a visitor's
// browser needs the same thing with a different payload — ask the page, wait
// for what it saw. Written once, with a type parameter, rather than a second
// copy of the same concurrency.
package pending

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrTimeout is what a caller gets when nobody answered in time.
//
// Distinguished from a failure on purpose: a browser that never replies is
// usually a page that closed or a visitor who walked away, and an agent told
// "timed out" can say so instead of retrying into the void.
var ErrTimeout = errors.New("no answer in time")

// ErrGone is returned when the registry is shut down with calls still waiting,
// so they fail immediately instead of hanging until their own deadline.
var ErrGone = errors.New("the other side went away")

type reply[T any] struct {
	value T
	err   error
}

// Registry tracks the calls currently waiting for an answer.
type Registry[T any] struct {
	mu     sync.Mutex
	waits  map[string]chan reply[T]
	closed bool
}

func New[T any]() *Registry[T] {
	return &Registry[T]{waits: map[string]chan reply[T]{}}
}

// Arm registers a call before it is sent.
//
// Arming first is not fussiness: an answer can come back before the send call
// has returned, and a registry that only learns about the call afterwards
// throws that answer away and waits for one that will never come again.
func (r *Registry[T]) Arm(id string) *Call[T] {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		ch := make(chan reply[T], 1)
		ch <- reply[T]{err: ErrGone}
		return &Call[T]{id: id, ch: ch, reg: r}
	}
	ch := make(chan reply[T], 1)
	r.waits[id] = ch
	return &Call[T]{id: id, ch: ch, reg: r}
}

// Call is one armed request.
type Call[T any] struct {
	id  string
	ch  chan reply[T]
	reg *Registry[T]
}

// Wait blocks until the answer arrives, the deadline passes, or the context is
// cancelled. It always releases its slot, so a timed-out call cannot leak.
func (c *Call[T]) Wait(ctx context.Context, timeout time.Duration) (T, error) {
	defer c.reg.forget(c.id)
	var zero T
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case rep := <-c.ch:
		return rep.value, rep.err
	case <-t.C:
		return zero, ErrTimeout
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// Cancel gives up on a call without waiting for it.
func (c *Call[T]) Cancel() { c.reg.forget(c.id) }

// Resolve delivers an answer. It reports whether anyone was still waiting —
// false means the call had already timed out, which is worth logging rather
// than ignoring: it is the signal that the far side is too slow.
func (r *Registry[T]) Resolve(id string, value T) bool {
	return r.deliver(id, reply[T]{value: value})
}

// Fail delivers an error instead of an answer.
func (r *Registry[T]) Fail(id string, err error) bool {
	return r.deliver(id, reply[T]{err: err})
}

func (r *Registry[T]) deliver(id string, rep reply[T]) bool {
	r.mu.Lock()
	ch, ok := r.waits[id]
	if ok {
		delete(r.waits, id)
	}
	r.mu.Unlock()
	if !ok {
		return false
	}
	ch <- rep
	return true
}

func (r *Registry[T]) forget(id string) {
	r.mu.Lock()
	delete(r.waits, id)
	r.mu.Unlock()
}

// Waiting is how many calls are outstanding. Used to notice a leak in tests,
// and to refuse new work when the far side has stopped answering.
func (r *Registry[T]) Waiting() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.waits)
}

// Close releases every waiting call at once. A session that ends must not
// leave an agent blocked on a page that no longer exists.
func (r *Registry[T]) Close() {
	r.mu.Lock()
	chans := make([]chan reply[T], 0, len(r.waits))
	for id, ch := range r.waits {
		chans = append(chans, ch)
		delete(r.waits, id)
	}
	r.closed = true
	r.mu.Unlock()
	for _, ch := range chans {
		ch <- reply[T]{err: ErrGone}
	}
}
