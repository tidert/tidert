package routes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Live dispatch state, pushed instead of polled.
//
// The dashboard used to ask Postgres, every three seconds and once per viewer,
// for a GROUP BY over the last five minutes of usage events. That is neither
// live - it answers "consumed something recently", not "is running now" - nor
// free: it costs a query per viewer per tick, over a table that only grows.
//
// The numbers it actually wants are already in memory, maintained by one
// atomic add per dispatch. This streams them. Nothing is added to the hot path
// and no database is touched: a viewer costs one goroutine and a ticker.
const (
	liveTickInterval = time.Second
	// A browser tab left open all night must not hold the connection for ever;
	// EventSource reconnects on its own, so ending is free.
	liveMaxDuration = 30 * time.Minute
)

type liveRow struct {
	CredID          string `json:"cred_id"`
	Inflight        int64  `json:"inflight"`
	TotalDispatched int64  `json:"total_dispatched"`
	Consecutive429s int    `json:"consecutive_429s"`
	Blocked         bool   `json:"blocked"`
	BlockedForS     int    `json:"blocked_for_s"`
}

type liveSnapshot struct {
	Instance     string          `json:"instance"`
	ObservedAt   string          `json:"observed_at"`
	Inflight     int64           `json:"inflight"`
	BlockedCount int             `json:"blocked_count"`
	Credentials  int             `json:"credentials"`
	Rows         []liveRow       `json:"rows"`
	View         json.RawMessage `json:"view,omitempty"`
}

// snapshot reads the in-memory store. Cheap and allocation-bounded by the
// number of credentials, not by traffic.
func (h *AdminHandler) snapshot() liveSnapshot {
	now := time.Now()
	s := liveSnapshot{
		Instance:   instanceID(),
		ObservedAt: now.UTC().Format(time.RFC3339),
		Rows:       []liveRow{},
	}
	if h.Health == nil {
		return s
	}
	for id, hh := range h.Health.All() {
		if hh == nil {
			continue
		}
		row := liveRow{
			CredID:          id,
			Inflight:        hh.Inflight,
			TotalDispatched: hh.TotalDispatched,
			Consecutive429s: hh.Consecutive429s,
			Blocked:         hh.Blocked,
		}
		if hh.Blocked && hh.BlockedUntil.After(now) {
			row.BlockedForS = int(hh.BlockedUntil.Sub(now).Seconds())
		}
		s.Inflight += hh.Inflight
		if row.Blocked {
			s.BlockedCount++
		}
		s.Rows = append(s.Rows, row)
	}
	s.Credentials = len(s.Rows)
	return s
}

// LiveSnapshot (GET /admin/live/snapshot) is the same payload as one frame of
// the stream, for a caller that wants a single read.
func (h *AdminHandler) LiveSnapshot(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, h.snapshot())
}

// LiveStream (GET /admin/live) pushes a snapshot every second over SSE.
func (h *AdminHandler) LiveStream(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError,
			errPayload("unsupported", "streaming unsupported by this server"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Proxies that buffer would defeat the whole point.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	var view <-chan []byte
	if h.Live != nil {
		ch, stop := h.Live.Subscribe()
		defer stop()
		view = ch
	}
	var last []byte
	send := func() bool {
		snap := h.snapshot()
		snap.View = last
		payload, err := json.Marshal(snap)
		if err != nil {
			return true // A bad frame is not worth dropping the connection.
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
			return false // Client gone.
		}
		flusher.Flush()
		return true
	}

	if view != nil {
		select {
		case last = <-view:
		case <-time.After(liveTickInterval):
		case <-r.Context().Done():
			return
		}
	}

	// One frame immediately, so the view fills the moment it subscribes rather
	// than sitting empty until the first tick.
	if !send() {
		return
	}

	ticker := time.NewTicker(liveTickInterval)
	defer ticker.Stop()
	deadline := time.After(liveMaxDuration)

	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline:
			return
		case b := <-view:
			last = b
			if !send() {
				return
			}
		case <-ticker.C:
			if view != nil {
				continue
			}
			if !send() {
				return
			}
		}
	}
}
