package bulkhead

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrInflightCapReached = errors.New("bulkhead: inflight cap reached")

type semaphore chan struct{}

type Bulkhead struct {
	mu      sync.Mutex
	gates   map[string]semaphore
	defCap  int
	timeout time.Duration
}

func New(defaultCap int, timeout time.Duration) *Bulkhead {
	if defaultCap <= 0 {
		defaultCap = 100
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Bulkhead{
		gates:   make(map[string]semaphore),
		defCap:  defaultCap,
		timeout: timeout,
	}
}

func (b *Bulkhead) gate(key string) semaphore {
	b.mu.Lock()
	defer b.mu.Unlock()
	if g, ok := b.gates[key]; ok {
		return g
	}
	g := make(semaphore, b.defCap)
	b.gates[key] = g
	return g
}

func (b *Bulkhead) Acquire(ctx context.Context, key string) (func(), error) {
	g := b.gate(key)
	deadline, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	select {
	case g <- struct{}{}:
		return func() { <-g }, nil
	case <-deadline.Done():
		if errors.Is(deadline.Err(), context.DeadlineExceeded) {
			return nil, ErrInflightCapReached
		}
		return nil, deadline.Err()
	}
}

func (b *Bulkhead) Stats() map[string]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]int, len(b.gates))
	for k, g := range b.gates {
		out[k] = len(g)
	}
	return out
}
