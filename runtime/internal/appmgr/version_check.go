package appmgr

import (
	"context"
	"log/slog"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

// versionCheckThrottle spaces out per-app Hub calls so a daemon with many
// installed apps doesn't burst-hammer the Hub every time this runs. The Hub
// client has no rate limiting of its own (see hubClient), so this is the
// only thing standing between a large install count and a request storm.
const versionCheckThrottle = 500 * time.Millisecond

// RefreshVersionCache walks every hub-sourced installed app and refreshes its
// cached "latest known version" from the Hub, one request at a time. Never
// called from a request path: GET /api/apps just reads the LatestKnownVersion
// column this writes (via metaFromRow) instead of hitting the Hub live per
// row. A per-app Hub failure is logged and skipped - it never clears a
// previously-cached value, so a transient Hub outage doesn't make an app's
// "update available" badge disappear.
func (m *gormManager) RefreshVersionCache(ctx context.Context) {
	var rows []models.App
	if err := m.cfg.DB.WithContext(ctx).
		Where("source LIKE ?", "hub://%").
		Find(&rows).Error; err != nil {
		m.cfg.Logger.Warn("appmgr: version cache - list hub apps failed", slog.String("err", err.Error()))
		return
	}
	if len(rows) == 0 {
		return
	}
	client := m.hubClient()
	for i, row := range rows {
		if ctx.Err() != nil {
			return
		}
		if i > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(versionCheckThrottle):
			}
		}
		publisher, pkg, _, err := ParseHubURI(row.Source)
		if err != nil {
			continue
		}
		latest, err := m.hubLatest(ctx, client, publisher, pkg, "")
		if err != nil {
			m.cfg.Logger.Debug("appmgr: version cache - resolve latest failed",
				slog.String("app_id", row.AppID), slog.String("err", err.Error()))
			continue
		}
		now := time.Now()
		if err := m.cfg.DB.WithContext(ctx).Model(&models.App{}).
			Where("app_id = ?", row.AppID).
			Updates(map[string]any{
				"latest_known_version": latest,
				"latest_checked_at":    now,
			}).Error; err != nil {
			m.cfg.Logger.Warn("appmgr: version cache - update failed",
				slog.String("app_id", row.AppID), slog.String("err", err.Error()))
		}
		m.metaCache.Delete(row.AppID)
	}
}
