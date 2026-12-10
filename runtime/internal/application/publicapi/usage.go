package publicapi

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

// Usage is counted in memory, as the gateway counts it: a message is checked
// against its limits and counted without reaching the database. In the
// background the counts move to public_usage in one batched write, and what
// other nodes counted is read back. On one node a limit is never passed; with
// several, a person may pass it by what the other nodes counted in the last
// moments. A stop writes what is left; a crash loses at most one flush.
const (
	usageFlushEvery   = time.Second
	usageRefreshEvery = 5 * time.Second
	// usageKeep is how far back the counts read at start and kept in memory go:
	// past the longest window a limit has (a month), plus margin.
	usageKeep = 40 * 24 * time.Hour
)

type usageKey struct {
	project, user, counter, window string
}

type usageCount struct {
	stored  float64 // in the database when last read or written
	pending float64 // counted here, not written yet
	resets  time.Time
	touched time.Time
}

type usageMeter struct {
	mu     sync.Mutex
	counts map[usageKey]*usageCount
	// writing serialises flushes and refreshes: one runs at a time.
	writing sync.Mutex
	since   time.Time
	started bool
}

var metersByDB sync.Map // *gorm.Config -> *usageMeter

func meterOf(db *gorm.DB) *usageMeter {
	m, _ := metersByDB.LoadOrStore(db.Config, &usageMeter{counts: map[usageKey]*usageCount{}})
	return m.(*usageMeter)
}

func (m *usageMeter) count(k usageKey) *usageCount {
	c := m.counts[k]
	if c == nil {
		c = &usageCount{}
		m.counts[k] = c
	}
	return c
}

// StartUsage loads the counts of the current windows, then writes and reads
// them back in the background until ctx ends, when it writes what is left. The
// daemon runs it with a background context: its statements are not a request's.
func StartUsage(ctx context.Context, db *gorm.DB) error {
	m := meterOf(db)
	m.writing.Lock()
	if m.started {
		m.writing.Unlock()
		return nil
	}
	m.started = true
	err := m.refresh(ctx, db, time.Now().Add(-usageKeep))
	m.writing.Unlock()
	if err != nil {
		return err
	}
	go func() {
		defer safego.Recover("publicapi.StartUsage")
		flush := time.NewTicker(usageFlushEvery)
		refresh := time.NewTicker(usageRefreshEvery)
		defer flush.Stop()
		defer refresh.Stop()
		for {
			select {
			case <-ctx.Done():
				if err := FlushUsage(context.WithoutCancel(ctx), db); err != nil {
					slog.Warn("plans: usage not written at stop", "err", err)
				}
				return
			case <-flush.C:
				if err := FlushUsage(ctx, db); err != nil {
					slog.Warn("plans: usage not written, retried at the next flush", "err", err)
				}
			case <-refresh.C:
				m.writing.Lock()
				err := m.refresh(ctx, db, m.since.Add(-usageRefreshEvery))
				m.writing.Unlock()
				if err != nil {
					slog.Warn("plans: other nodes' usage not read", "err", err)
				}
			}
		}
	}()
	return nil
}

// FlushUsage writes the counts not written yet, in one statement.
func FlushUsage(ctx context.Context, db *gorm.DB) error {
	m := meterOf(db)
	m.writing.Lock()
	defer m.writing.Unlock()
	now := time.Now()
	m.mu.Lock()
	var rows []models.PublicUsage
	taken := map[usageKey]float64{}
	for k, c := range m.counts {
		if c.pending != 0 {
			taken[k] = c.pending
			rows = append(rows, models.PublicUsage{ProjectID: k.project, EndUserID: k.user, Counter: k.counter, Bucket: k.window, Used: c.pending, UpdatedAt: now})
		}
	}
	m.mu.Unlock()
	if len(rows) == 0 {
		return nil
	}
	err := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "project_id"}, {Name: "end_user_id"}, {Name: "counter"}, {Name: "bucket"}},
		DoUpdates: clause.Assignments(map[string]any{
			"used":       gorm.Expr("public_usage.used + excluded.used"),
			"updated_at": gorm.Expr("excluded.updated_at"),
		}),
	}).CreateInBatches(&rows, 500).Error
	if err != nil {
		return err
	}
	m.mu.Lock()
	for k, n := range taken {
		if c := m.counts[k]; c != nil {
			c.pending -= n
			c.stored += n
		}
	}
	m.mu.Unlock()
	return nil
}

// refresh reads back the counts written since a moment, by any node, and drops
// the counts of windows long over.
func (m *usageMeter) refresh(ctx context.Context, db *gorm.DB, since time.Time) error {
	started := time.Now()
	var rows []models.PublicUsage
	if err := db.WithContext(ctx).Where("updated_at >= ?", since).Find(&rows).Error; err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range rows {
		c := m.count(usageKey{project: r.ProjectID, user: r.EndUserID, counter: r.Counter, window: r.Bucket})
		c.stored = r.Used
		if c.touched.IsZero() {
			c.touched = r.UpdatedAt
		}
	}
	for k, c := range m.counts {
		if c.pending == 0 && started.Sub(c.touched) > usageKeep {
			delete(m.counts, k)
		}
	}
	m.since = started
	return nil
}

// used is what is counted for a key: written and not.
func (m *usageMeter) used(k usageKey) (float64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.counts[k]
	if !ok {
		return 0, false
	}
	return c.stored + c.pending, true
}
