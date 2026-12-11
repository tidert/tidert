package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
	"github.com/tidert/tidert/runtime/internal/platform/safego"
)

// startKBRecrawlScheduler runs a lightweight background loop that keeps scheduled
// website sources fresh. It NEVER touches the agent loop, offloads the crawl to
// the worker like a manual re-index, and — critically — re-resolves the plan's
// quota from the document's stored plan and the workspace's LIVE used-bytes, so
// a scheduled crawl can never push a user past their quota, even after a plan
// change or as their storage fills up.
func (d *Daemon) startKBRecrawlScheduler(ctx context.Context) {
	if d.gdb == nil {
		return
	}
	go func() {
		defer safego.Recover("server.startKBRecrawlScheduler")
		// A slow cadence is fine: schedules are daily/weekly/monthly.
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		// One pass shortly after boot, then on the ticker.
		timer := time.NewTimer(90 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if d.leads(ctx, "kb-recrawl", 15*time.Minute) {
					d.runDueRecrawls(ctx)
				}
			case <-ticker.C:
				if d.leads(ctx, "kb-recrawl", 15*time.Minute) {
					d.runDueRecrawls(ctx)
				}
			}
		}
	}()
}

// runDueRecrawls re-crawls every website source whose schedule is due. Each is
// processed one at a time (the heavy work is already bounded in the worker); a
// due source is advanced to its next run immediately so a slow crawl can't cause
// a pile-up on the next tick.
func (d *Daemon) runDueRecrawls(ctx context.Context) {
	var due []models.KBDocument
	now := time.Now()
	if err := d.gdb.WithContext(ctx).
		Where("source_type = ? AND schedule <> '' AND schedule <> 'off' AND status <> ? AND next_run <= ?",
			"website", "indexing", now).
		Limit(50).Find(&due).Error; err != nil {
		return
	}
	for i := range due {
		doc := due[i]
		// Advance the schedule up-front (so we don't re-pick it while it runs).
		d.gdb.Model(&models.KBDocument{}).Where("id = ?", doc.ID).
			Updates(map[string]any{"next_run": nextRunFrom(doc.Schedule, now), "updated_at": now})
		d.recrawlOne(ctx, doc)
	}
}

// recrawlOne re-indexes a single website source: resolve its KB scope, compute
// the QUOTA caps from the stored plan and live usage, delete the old vectors,
// then re-crawl within those caps.
func (d *Daemon) recrawlOne(ctx context.Context, doc models.KBDocument) {
	// Resolve the owner scope from the KB (never trust the row alone).
	var kbRow models.KnowledgeBase
	if err := d.gdb.WithContext(ctx).First(&kbRow, "id = ?", doc.KBID).Error; err != nil {
		return
	}

	// Quota caps from the SNAPSHOT plan (no request available in the background).
	q := d.kbQuotaForPlan(doc.Plan)
	maxPages := 2000
	if q != kbQuotaUnlimited && q.MaxWebsitePages > 0 {
		maxPages = int(q.MaxWebsitePages)
	}
	totalCap := int64(0)
	if q != kbQuotaUnlimited {
		totalCap = q.MaxTotalBytes
	}

	// Restore crawl opts + sealed auth headers.
	var wo struct {
		Files    bool `json:"files"`
		RenderJS bool `json:"render_js"`
	}
	_ = json.Unmarshal([]byte(doc.Opts), &wo)
	var headers map[string]string
	if doc.AuthEnc != "" && d.sealer != nil {
		if plain, oErr := d.sealer.Open(doc.AuthEnc); oErr == nil {
			_ = json.Unmarshal(plain, &headers)
		}
	}

	// Delete-first (no duplicates/orphans), reset to indexing, then re-crawl. The
	// crawl itself recomputes the remaining byte budget live inside ingestKBWebsite
	// (totalCap - used), so it stops before exceeding quota.
	d.deleteDocVectors(ctx, kbRow.OwnerScope, doc.KBID, &doc)
	d.gdb.Model(&models.KBDocument{}).Where("id = ?", doc.ID).
		Updates(map[string]any{"status": "indexing", "chunks": 0, "error": "", "pages": "", "updated_at": time.Now()})

	d.logger.Info("kb: scheduled re-crawl", slog.String("doc", doc.ID), slog.String("url", doc.URL), slog.String("schedule", doc.Schedule))
	d.ingestKBWebsite(kbRow.OwnerScope, doc.KBID, doc.ID, doc.URL, maxPages, totalCap,
		kbWebsiteOpts{Files: wo.Files, RenderJS: wo.RenderJS, Headers: headers})
}

// setKBDocSchedule updates a website source's re-crawl schedule + refreshes the
// stored plan snapshot from the live request. Ownership/scope is checked by the
// caller via kb.Store.Get.
func (d *Daemon) setKBDocSchedule(kbID, docID, schedule, plan string) error {
	sched := normalizeSchedule(schedule)
	return d.gdb.Model(&models.KBDocument{}).
		Where("id = ? AND kb_id = ? AND source_type = ?", docID, kbID, "website").
		Updates(map[string]any{
			"schedule":   sched,
			"next_run":   nextRunFrom(sched, time.Now()),
			"plan":       plan,
			"updated_at": time.Now(),
		}).Error
}
