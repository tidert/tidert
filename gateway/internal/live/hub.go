package live

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/tidert/tidert/gateway/internal/safego"
)

const (
	tick         = time.Second
	viewSessions = 50
)

type Shared interface {
	Watch(ctx context.Context) error
	Watched(ctx context.Context) (bool, error)
	Publish(ctx context.Context, p Part) error
	Others(ctx context.Context, self string) ([]Part, error)
}

type Hub struct {
	Instance string
	Registry *Registry
	Window   *Window
	Shared   Shared

	mu      sync.Mutex
	subs    map[chan []byte]struct{}
	running bool
	last    []byte
}

func (h *Hub) Subscribe() (<-chan []byte, func()) {
	ch := make(chan []byte, 1)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = make(map[chan []byte]struct{})
	}
	h.subs[ch] = struct{}{}
	start := !h.running
	h.running = true
	last := h.last
	h.mu.Unlock()
	if last != nil {
		ch <- last
	}
	if start {
		safego.Go("live.hub", h.loop)
	} else if last == nil {
		h.push(h.frame(context.Background()))
	}
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *Hub) Frame(ctx context.Context) []byte { return h.frame(ctx) }

func (h *Hub) loop() {
	t := time.NewTicker(tick)
	defer t.Stop()
	h.push(h.frame(context.Background()))
	for range t.C {
		h.mu.Lock()
		if len(h.subs) == 0 {
			h.running = false
			h.last = nil
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
		h.push(h.frame(context.Background()))
	}
}

func (h *Hub) push(b []byte) {
	if b == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last = b
	for ch := range h.subs {
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- b:
		default:
		}
	}
}

func (h *Hub) frame(ctx context.Context) []byte {
	now := time.Now()
	parts := []Part{BuildPart(h.Instance, now, h.Registry, h.Window, viewSessions)}
	if h.Shared != nil {
		c, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		if err := h.Shared.Watch(c); err != nil {
			log.Debug().Err(err).Msg("live: could not mark the view as watched")
		}
		others, err := h.Shared.Others(c, h.Instance)
		cancel()
		if err != nil {
			log.Debug().Err(err).Msg("live: could not read the other instances")
		}
		parts = append(parts, others...)
	}
	b, err := json.Marshal(Merge(parts, viewSessions))
	if err != nil {
		return nil
	}
	return b
}

func (h *Hub) Publish(ctx context.Context) {
	if h.Shared == nil {
		return
	}
	safego.GoForever(ctx, "live.publish", func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			c, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
			if on, err := h.Shared.Watched(c); err == nil && on {
				if err := h.Shared.Publish(c, BuildPart(h.Instance, time.Now(), h.Registry, h.Window, partSessions)); err != nil {
					log.Debug().Err(err).Msg("live: could not share this instance's activity")
				}
			}
			cancel()
		}
	})
}
