// Package directory keeps the users the gateway sees: their id, and the
// email and name their tokens carried. A request only touches memory; the
// rows are written in batches in the background.
package directory

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
)

// rewriteAfter is how long a seen user is not written again.
const rewriteAfter = 5 * time.Minute

// maxPending bounds the users waiting for the next write.
const maxPending = 100_000

type entry struct {
	email, name string
	seen        time.Time
}

// Directory buffers sightings and writes them.
type Directory struct {
	pool     *db.Pool
	mu       sync.Mutex
	pending  map[string]entry
	lastSent map[string]time.Time
	interval time.Duration
	done     chan struct{}
}

func New(pool *db.Pool) *Directory {
	return &Directory{pool: pool, pending: map[string]entry{}, lastSent: map[string]time.Time{}, interval: 5 * time.Second}
}

// Saw records that a user made a request. Pure memory.
func (d *Directory) Saw(userID, email, name string) {
	if d == nil || userID == "" {
		return
	}
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if last, ok := d.lastSent[userID]; ok && now.Sub(last) < rewriteAfter {
		if prev, ok := d.pending[userID]; !ok || (prev.email == email && prev.name == name) {
			return
		}
	}
	if len(d.pending) >= maxPending {
		return
	}
	d.pending[userID] = entry{email: email, name: name, seen: now}
}

// Start writes the sightings every interval until ctx is done.
func (d *Directory) Start(ctx context.Context) {
	d.done = make(chan struct{})
	go func() {
		defer close(d.done)
		t := time.NewTicker(d.interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := d.Flush(ctx); err != nil {
					log.Warn().Err(err).Msg("directory: flush failed")
				}
			}
		}
	}()
}

// Stop waits for the background loop to end and writes what is left.
func (d *Directory) Stop(ctx context.Context) error {
	if d == nil {
		return nil
	}
	if d.done != nil {
		select {
		case <-d.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return d.Flush(ctx)
}

// Flush writes the pending sightings in one statement per batch.
func (d *Directory) Flush(ctx context.Context) error {
	if d == nil || d.pool == nil {
		return nil
	}
	d.mu.Lock()
	batch := d.pending
	d.pending = map[string]entry{}
	now := time.Now()
	for id := range batch {
		d.lastSent[id] = now
	}
	for id, at := range d.lastSent {
		if now.Sub(at) > rewriteAfter {
			delete(d.lastSent, id)
		}
	}
	d.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	ids := make([]string, 0, len(batch))
	emails := make([]string, 0, len(batch))
	names := make([]string, 0, len(batch))
	seen := make([]time.Time, 0, len(batch))
	for id, e := range batch {
		ids, emails, names, seen = append(ids, id), append(emails, e.email), append(names, e.name), append(seen, e.seen)
	}
	_, err := d.pool.Exec(ctx, `
		INSERT INTO gateway_users (user_id, email, name, first_seen_at, last_seen_at)
		SELECT u, NULLIF(e, ''), NULLIF(n, ''), s, s
		FROM UNNEST($1::text[], $2::text[], $3::text[], $4::timestamptz[]) AS x(u, e, n, s)
		ON CONFLICT (user_id) DO UPDATE SET
			email = COALESCE(EXCLUDED.email, gateway_users.email),
			name = COALESCE(EXCLUDED.name, gateway_users.name),
			last_seen_at = GREATEST(gateway_users.last_seen_at, EXCLUDED.last_seen_at)
	`, ids, emails, names, seen)
	if err != nil {
		d.mu.Lock()
		for id, e := range batch {
			if _, newer := d.pending[id]; !newer && len(d.pending) < maxPending {
				d.pending[id] = e
			}
			delete(d.lastSent, id)
		}
		d.mu.Unlock()
	}
	return err
}
