// Package errsink is a hot-path-safe error collector. The daemon's request path
// only ever calls Capture, which does a single non-blocking channel send and
// returns immediately — it NEVER blocks, allocates on a slow path, touches a
// database, or does I/O. A full buffer drops the event on the floor rather than
// slow the caller by a nanosecond. All the real work (dedup, formatting, the
// SQLite write) happens in one background goroutine, completely off the request
// path. The store is an isolated SQLite file, separate from the main DB, so it
// can never affect production data or the hot path.
package errsink

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Event is a single captured error. Building one is cheap (no formatting) so it
// is safe to construct on the request path.
type Event struct {
	Kind      string // "panic" | "http_500" | "turn_failed" | …
	Source    string // handler path / component that failed
	Message   string
	Stack     string
	UserID    string
	AppID     string
	SessionID string
}

// ErrorRow is the aggregated, triage-friendly form: identical errors collapse to
// one row with a count and a first/last-seen window, so a storm of the same
// panic doesn't bury the store — you see "this broke 4,102 times since 09:12".
type ErrorRow struct {
	Fingerprint string    `gorm:"primaryKey;size:64"`
	Kind        string    `gorm:"size:32;index"`
	Source      string    `gorm:"size:512"`
	Message     string    `gorm:"type:text"`
	SampleStack string    `gorm:"type:text"`
	LastUserID  string    `gorm:"size:128"`
	LastAppID   string    `gorm:"size:128"`
	LastSession string    `gorm:"size:128"`
	Count       int64     `gorm:"not null;default:0"`
	FirstSeen   time.Time `gorm:"index"`
	LastSeen    time.Time `gorm:"index"`
	Resolved    bool      `gorm:"not null;default:false;index"`
}

func (ErrorRow) TableName() string { return "error_events" }

// maxCapturesPerSec caps how many events reach the channel per second. It exists
// purely to protect the channel's internal mutex from contention during an error
// STORM (millions of errors/sec) — the gate is a couple of lock-free atomic ops,
// so the overwhelming majority of a storm short-circuits without ever touching
// the channel. Under normal operation the error rate is a handful/sec and the
// gate is never hit.
const maxCapturesPerSec = 2000

const (
	// defaultRetention: rows whose last occurrence is older than this are pruned
	// so the store can never grow without bound.
	defaultRetention = 14 * 24 * time.Hour
	// pruneEvery: how often the background pruner sweeps. Off the hot path.
	pruneEvery = time.Hour
	// hardRowCap: an absolute safety ceiling — even within the retention window,
	// keep at most this many groups (oldest-last-seen pruned first).
	hardRowCap = 5000
)

// Sink is the collector. A nil *Sink is valid and turns every method into a
// no-op, so callers never need to nil-check.
type Sink struct {
	ch     chan Event
	db     *gorm.DB
	logger *slog.Logger

	// Lock-free rate gate (see allow). Atomics only — no mutex on the capture path.
	winStart atomic.Int64 // unix-nano start of the current 1s window
	winCount atomic.Int64 // captures counted in the current window

	retention time.Duration

	stopOnce sync.Once
	done     chan struct{}
}

// New opens the isolated error store at dbPath and starts the background drain.
// A failure to open is returned; the daemon should log it and continue with a
// nil sink (error capture simply becomes a no-op — never fatal).
func New(dbPath string, log *slog.Logger) (*Sink, error) {
	if log == nil {
		log = slog.Default()
	}
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, err
	}
	// WAL + a busy timeout so the daemon (writer) and the web dashboard (reader,
	// occasional resolve/purge writer) can share this file concurrently without
	// blocking each other.
	db.Exec("PRAGMA journal_mode=WAL;")
	db.Exec("PRAGMA busy_timeout=5000;")
	if err := db.AutoMigrate(&ErrorRow{}); err != nil {
		return nil, err
	}
	s := &Sink{
		// Bounded buffer: a burst beyond this is dropped, never queued unbounded.
		ch:        make(chan Event, 4096),
		db:        db,
		logger:    log,
		retention: defaultRetention,
		done:      make(chan struct{}),
	}
	safego.Go("errsink.drain", func() { s.drain() })
	safego.Go("errsink.pruneLoop", func() { s.pruneLoop() })
	return s, nil
}

// Capture records an error. HOT-PATH SAFE: one non-blocking send, then return.
// If the buffer is full the event is dropped — we degrade the alerting, never
// the daemon. Safe to call on a nil sink.
func (s *Sink) Capture(ev Event) {
	if s == nil {
		return
	}
	// Lock-free storm gate FIRST: in a flood, most calls return here on a couple
	// of atomics without ever reaching (and contending on) the channel mutex.
	if !s.allow() {
		return
	}
	select {
	case s.ch <- ev:
	default:
		// Buffer full → drop. Better to lose an error report than to slow a
		// request by even one blocked send.
	}
}

// allow is the lock-free per-second rate gate. It uses only atomic loads/stores/
// adds (no mutex), so it stays cheap and contention-free even when hammered from
// every core at once. The window reset is intentionally racy — a slightly fuzzy
// per-second cap is exactly what we want; correctness of the cap to the event is
// irrelevant, never blocking the caller is what matters.
func (s *Sink) allow() bool {
	now := time.Now().UnixNano()
	start := s.winStart.Load()
	if now-start > int64(time.Second) {
		s.winStart.Store(now)
		s.winCount.Store(0)
	}
	return s.winCount.Add(1) <= maxCapturesPerSec
}

// Stop flushes nothing extra but ends the drain goroutine cleanly.
func (s *Sink) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() { close(s.done) })
}

func (s *Sink) drain() {
	for {
		select {
		case <-s.done:
			return
		case ev := <-s.ch:
			s.persist(ev)
		}
	}
}

func (s *Sink) persist(ev Event) {
	now := time.Now().UTC()
	fp := fingerprint(ev.Kind, ev.Source, ev.Message)
	row := ErrorRow{
		Fingerprint: fp,
		Kind:        clip(ev.Kind, 32),
		Source:      clip(ev.Source, 512),
		Message:     clip(ev.Message, 8000),
		SampleStack: clip(ev.Stack, 16000),
		LastUserID:  clip(ev.UserID, 128),
		LastAppID:   clip(ev.AppID, 128),
		LastSession: clip(ev.SessionID, 128),
		Count:       1,
		FirstSeen:   now,
		LastSeen:    now,
	}
	// Upsert: on a repeat fingerprint, bump the count + refresh last-seen/sample
	// and re-open it (resolved=false) so a recurrence resurfaces. First insert
	// keeps FirstSeen. All of this runs off the request path.
	err := s.db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "fingerprint"}},
		DoUpdates: clause.Assignments(map[string]any{
			"count":        gorm.Expr("error_events.count + 1"),
			"last_seen":    now,
			"sample_stack": row.SampleStack,
			"message":      row.Message,
			"last_user_id": row.LastUserID,
			"last_app_id":  row.LastAppID,
			"last_session": row.LastSession,
			"resolved":     false,
		}),
	}).Create(&row).Error
	if err != nil && s.logger != nil {
		s.logger.Warn("errsink: persist failed (non-fatal)", "err", err.Error())
	}
}

// Recent returns the most recently-seen error groups for triage, newest first.
func (s *Sink) Recent(limit int, includeResolved bool) ([]ErrorRow, error) {
	if s == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := s.db.Order("last_seen desc").Limit(limit)
	if !includeResolved {
		q = q.Where("resolved = ?", false)
	}
	var rows []ErrorRow
	err := q.Find(&rows).Error
	return rows, err
}

// Resolve marks one error group handled.
func (s *Sink) Resolve(fingerprint string) error {
	if s == nil {
		return nil
	}
	return s.db.Model(&ErrorRow{}).Where("fingerprint = ?", fingerprint).
		Update("resolved", true).Error
}

// PurgeOlderThan deletes every error group whose last occurrence predates the
// cutoff. Returns the number of groups removed. Used by both the automatic
// pruner and the dashboard's manual "clear old logs" action.
func (s *Sink) PurgeOlderThan(cutoff time.Time) (int64, error) {
	if s == nil {
		return 0, nil
	}
	res := s.db.Where("last_seen < ?", cutoff).Delete(&ErrorRow{})
	return res.RowsAffected, res.Error
}

// pruneLoop runs entirely off the request path: it periodically enforces both
// the time-based retention window and the absolute row cap, so errors.db can
// never grow without bound. VACUUM reclaims the freed pages so the file shrinks.
func (s *Sink) pruneLoop() {
	t := time.NewTicker(pruneEvery)
	defer t.Stop()
	s.pruneOnce() // run once at startup so a long-stopped daemon cleans up promptly
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			s.pruneOnce()
		}
	}
}

func (s *Sink) pruneOnce() {
	ret := s.retention
	if ret <= 0 {
		ret = defaultRetention
	}
	// 1. Time-based retention.
	if _, err := s.PurgeOlderThan(time.Now().Add(-ret)); err != nil && s.logger != nil {
		s.logger.Warn("errsink: retention purge failed (non-fatal)", "err", err.Error())
	}
	// 2. Hard row cap: if still over the ceiling, drop the oldest groups.
	var n int64
	if err := s.db.Model(&ErrorRow{}).Count(&n).Error; err == nil && n > hardRowCap {
		var cutoff time.Time
		row := struct{ LastSeen time.Time }{}
		if err := s.db.Model(&ErrorRow{}).Select("last_seen").
			Order("last_seen desc").Offset(hardRowCap).Limit(1).
			Scan(&row).Error; err == nil && !row.LastSeen.IsZero() {
			cutoff = row.LastSeen
			_ = s.db.Where("last_seen <= ?", cutoff).Delete(&ErrorRow{})
		}
	}
	s.db.Exec("VACUUM;")
}

var (
	reHex = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	reNum = regexp.MustCompile(`\b\d+\b`)
)

// fingerprint groups "the same" error: identical kind+source and a message with
// its variable bits (ids, hashes, numbers) normalized away, so "user a1b2 not
// found" and "user c3d4 not found" collapse into one triage row.
func fingerprint(kind, source, message string) string {
	norm := strings.ToLower(message)
	norm = reHex.ReplaceAllString(norm, "#")
	norm = reNum.ReplaceAllString(norm, "#")
	sum := sha256.Sum256([]byte(kind + "|" + source + "|" + norm))
	return hex.EncodeToString(sum[:16])
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
