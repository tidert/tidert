package dbaccess

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type Manager struct {
	mu       sync.Mutex
	conns    map[string]*mentry
	inflight map[string]*inflightOpen
	max      int
	ttl      time.Duration
}

type mentry struct {
	db        DB
	usedAt    time.Time
	ephemeral bool
	inUse     atomic.Int32
}

// inflightOpen lets concurrent Named() callers for the same key coalesce
// into a single physical Open() instead of each opening their own
// connection and then having every earlier winner's handle closed out from
// under it as later winners overwrite the cache entry.
type inflightOpen struct {
	done chan struct{}
}

func NewManager(maxConns int, ttl time.Duration) *Manager {
	if maxConns <= 0 {
		maxConns = 256
	}
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	return &Manager{conns: map[string]*mentry{}, inflight: map[string]*inflightOpen{}, max: maxConns, ttl: ttl}
}

func key(app, id string) string { return app + "\x00" + id }

func connKey(app string, cfg ConnConfig) string {
	return key(app, cfg.Name) + "\x00" + connFingerprint(cfg)
}

func connFingerprint(cfg ConnConfig) string {
	ident := struct {
		Kind     string         `json:"k"`
		DSN      string         `json:"d"`
		Security SecurityPolicy `json:"s"`
	}{cfg.Kind, cfg.DSN, cfg.Security}
	b, err := json.Marshal(ident)
	if err != nil {
		b = []byte(cfg.Kind + "\x00" + cfg.DSN)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

// refDB marks its entry busy for the duration of each call so the pool's
// LRU/TTL eviction (evictLocked) never closes a connection a caller is
// actively using to make room for an unrelated app's new connection.
type refDB struct {
	inner DB
	e     *mentry
}

func (r *refDB) Kind() string { return r.inner.Kind() }
func (r *refDB) Close() error { return r.inner.Close() }

// Unwrap exposes the wrapped backend DB (e.g. for identity comparisons in
// tests); production code should only ever need the DB interface itself.
func (r *refDB) Unwrap() DB { return r.inner }
func (r *refDB) Query(ctx context.Context, query string, args ...any) (*Result, error) {
	r.e.inUse.Add(1)
	defer r.e.inUse.Add(-1)
	return r.inner.Query(ctx, query, args...)
}
func (r *refDB) Schema(ctx context.Context) (*Catalog, error) {
	r.e.inUse.Add(1)
	defer r.e.inUse.Add(-1)
	return r.inner.Schema(ctx)
}

type refDBStreamer struct{ *refDB }

func (r *refDBStreamer) QueryStream(ctx context.Context, query string, fn func(Row) error) error {
	r.e.inUse.Add(1)
	defer r.e.inUse.Add(-1)
	return r.inner.(Streamer).QueryStream(ctx, query, fn)
}

// wrapRef preserves Streamer capability detection (db.(Streamer)) - a plain
// *refDB must never satisfy Streamer for a backend that doesn't implement it.
func wrapRef(inner DB, e *mentry) DB {
	base := &refDB{inner: inner, e: e}
	if _, ok := inner.(Streamer); ok {
		return &refDBStreamer{refDB: base}
	}
	return base
}

type unwrapper interface{ Unwrap() DB }

// unwrapDB returns the backend DB a Manager handle wraps, or db unchanged if
// it isn't wrapped - for identity comparisons (tests only; production code
// should only ever need the DB interface itself).
func unwrapDB(db DB) DB {
	if u, ok := db.(unwrapper); ok {
		return u.Unwrap()
	}
	return db
}

func (m *Manager) Named(ctx context.Context, app string, cfg ConnConfig) (DB, error) {
	k := connKey(app, cfg)
	for {
		m.mu.Lock()
		if e, ok := m.conns[k]; ok {
			e.usedAt = time.Now()
			m.mu.Unlock()
			return wrapRef(e.db, e), nil
		}
		if inf, ok := m.inflight[k]; ok {
			m.mu.Unlock()
			select {
			case <-inf.done:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		inf := &inflightOpen{done: make(chan struct{})}
		m.inflight[k] = inf
		m.mu.Unlock()

		db, err := Open(ctx, cfg)
		if err == nil {
			m.store(k, &mentry{db: db, usedAt: time.Now()})
		}
		m.mu.Lock()
		delete(m.inflight, k)
		m.mu.Unlock()
		close(inf.done)

		if err != nil {
			return nil, err
		}
		continue
	}
}

func (m *Manager) Open(ctx context.Context, app string, cfg ConnConfig) (string, DB, error) {
	db, err := Open(ctx, cfg)
	if err != nil {
		return "", nil, err
	}
	id := "conn_" + randID()
	m.store(key(app, id), &mentry{db: db, usedAt: time.Now(), ephemeral: true})
	return id, db, nil
}

func (m *Manager) Get(app, id string) (DB, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.conns[key(app, id)]; ok {
		e.usedAt = time.Now()
		return wrapRef(e.db, e), true
	}
	return nil, false
}

func (m *Manager) Close(app, id string) error {
	m.mu.Lock()
	k := key(app, id)
	e := m.conns[k]
	if e != nil {
		delete(m.conns, k)
	} else {
		prefix := k + "\x00"
		for ck, ce := range m.conns {
			if len(ck) > len(prefix) && ck[:len(prefix)] == prefix {
				k, e = ck, ce
				delete(m.conns, ck)
				break
			}
		}
	}
	m.mu.Unlock()
	if e == nil {
		return fmt.Errorf("no such connection %q", id)
	}
	waitForIdle(e, closeWaitTimeout)
	return e.db.Close()
}

const closeWaitTimeout = 5 * time.Second

func waitForIdle(e *mentry, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for e.inUse.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
}

func (m *Manager) store(k string, e *mentry) {
	m.mu.Lock()
	if old := m.conns[k]; old != nil {
		if old.inUse.Load() > 0 {
			// A caller is actively using the entry this key already points
			// to (edge case: only reachable if that entry survived eviction
			// while somehow not yet visible to a fresh open of the same
			// key). Keep serving them; don't orphan the connection we just
			// opened underneath them.
			m.mu.Unlock()
			_ = e.db.Close()
			return
		}
		_ = old.db.Close()
	}
	m.conns[k] = e
	m.evictLocked(time.Now())
	m.mu.Unlock()
}

func (m *Manager) evictLocked(now time.Time) {
	for k, e := range m.conns {
		if e.inUse.Load() > 0 {
			continue
		}
		if now.Sub(e.usedAt) > m.ttl {
			_ = e.db.Close()
			delete(m.conns, k)
		}
	}
	for len(m.conns) > m.max {
		var oldestK string
		var oldest time.Time
		found := false
		for k, e := range m.conns {
			if e.inUse.Load() > 0 {
				continue
			}
			if !found || e.usedAt.Before(oldest) {
				oldestK, oldest, found = k, e.usedAt, true
			}
		}
		if !found {
			// Every remaining entry is actively in use - accept temporarily
			// exceeding max rather than closing a connection out from under
			// a live caller.
			break
		}
		_ = m.conns[oldestK].db.Close()
		delete(m.conns, oldestK)
	}
}

func (m *Manager) Shutdown() {
	m.mu.Lock()
	for k, e := range m.conns {
		_ = e.db.Close()
		delete(m.conns, k)
	}
	m.mu.Unlock()
}

func randID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
