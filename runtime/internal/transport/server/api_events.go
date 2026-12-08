package server

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
)

const (
	maxEventBufferSize = 100

	maxRecentWindow = 5 * time.Minute
)

type eventBuffer struct {
	mu      sync.RWMutex
	events  []ports.Event
	maxSize int

	added   atomic.Uint64
	evicted atomic.Uint64
	fetched atomic.Uint64
}

var globalEventBuffer = &eventBuffer{
	events:  make([]ports.Event, 0, maxEventBufferSize),
	maxSize: maxEventBufferSize,
}

func (b *eventBuffer) addEvent(evt ports.Event) {
	if !b.mu.TryLock() {
		b.evicted.Add(1)
		return
	}
	defer b.mu.Unlock()

	if len(b.events) >= b.maxSize {
		b.events = b.events[1:]
		b.evicted.Add(1)
	}
	b.events = append(b.events, evt)
	b.added.Add(1)
}

func (b *eventBuffer) recentEvents(since time.Time) []ports.Event {
	b.mu.RLock()
	defer b.mu.RUnlock()

	cutoff := time.Now().UTC().Add(-maxRecentWindow)
	if since.Before(cutoff) {
		since = cutoff
	}

	var result []ports.Event
	for _, evt := range b.events {
		if ts, ok := evt.Metadata["timestamp"].(string); ok {
			if t, err := time.Parse(time.RFC3339, ts); err == nil && t.After(since) {
				result = append(result, evt)
			}
		}
	}
	b.fetched.Add(1)
	return result
}

func (d *Daemon) subscribeToEventBus() {
	if d.eventBus == nil {
		return
	}
	_, _ = d.eventBus.Subscribe("", func(ctx context.Context, evt ports.Event) error {
		if evt.Metadata == nil {
			evt.Metadata = make(map[string]any)
		}
		if _, ok := evt.Metadata["timestamp"]; !ok {
			evt.Metadata["timestamp"] = time.Now().UTC().Format(time.RFC3339)
		}
		globalEventBuffer.addEvent(evt)
		return nil
	})
}

var browserFrameTopics = map[string]string{
	"web.browser.frame":     "web.browser.frame",
	"web.browser.live":      "web.browser.live",
	"browser.browser.frame": "web.browser.frame",
	"browser.browser.live":  "web.browser.live",
}

func (d *Daemon) subscribeBrowserFrames() {
	if d.eventBus == nil || d.rt == nil {
		return
	}
	for topic, clientEvent := range browserFrameTopics {
		name := clientEvent
		_, _ = d.eventBus.Subscribe(topic, func(ctx context.Context, evt ports.Event) error {
			sid, _ := evt.Metadata["session_id"].(string)
			if sid == "" {
				return nil
			}
			payload := map[string]any{"session_id": sid}
			if data, ok := evt.Data.(map[string]any); ok {
				for k, v := range data {
					payload[k] = v
				}
			}
			return d.rt.Emit(context.Background(), bridgeNamespace, "session:"+sid, name, payload)
		})
	}
}

type eventsResponse struct {
	Events []ports.Event `json:"events"`
	Count  int           `json:"count"`
}

func (d *Daemon) handleEventsRecent(w http.ResponseWriter, r *http.Request) {
	// The global buffer holds EVERY session's events (ids, tool output, flow
	// state) with no per-user scoping, so exposing it to any authenticated user
	// leaks other tenants' live activity. Regular clients get their own live
	// events through session-scoped socket.io rooms, never this endpoint —
	// restrict it to admins (a debugging surface). When auth is off (single-user
	// desktop) there is only one tenant, so it stays open.
	if d.cfg != nil && d.cfg.Auth.Enabled && !callerIsAdmin(r.Context()) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	sinceStr := r.URL.Query().Get("since")
	var since time.Time
	if sinceStr != "" {
		var err error
		since, err = time.Parse(time.RFC3339, sinceStr)
		if err != nil {
			http.Error(w, "invalid 'since' parameter (use RFC3339)", http.StatusBadRequest)
			return
		}
	} else {
		since = time.Now().UTC().Add(-60 * time.Second)
	}

	events := globalEventBuffer.recentEvents(since)
	if events == nil {
		events = []ports.Event{}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(eventsResponse{
		Events: events,
		Count:  len(events),
	})
}
