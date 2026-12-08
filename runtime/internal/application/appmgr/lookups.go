package appmgr

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	persistdb "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"

	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/codegen"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func (m *gormManager) List(ctx context.Context, includeDisabled bool) ([]App, error) {
	q := m.cfg.DB.WithContext(ctx).Order("name ASC, app_id ASC")
	if !includeDisabled {
		q = q.Where("enabled = ?", true)
	}
	var rows []models.App
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]App, len(rows))
	for i := range rows {
		out[i] = *metaFromRow(&rows[i])
		m.enrichMeta(&out[i])
	}
	return out, nil
}

func (m *gormManager) ListDisabled(ctx context.Context) ([]App, error) {
	var rows []models.App
	err := m.cfg.DB.WithContext(ctx).Where("enabled = ?", false).
		Order("name ASC, app_id ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]App, len(rows))
	for i := range rows {
		out[i] = *metaFromRow(&rows[i])
	}
	return out, nil
}

func (m *gormManager) GetApp(ctx context.Context, appID string) (*App, error) {
	if v, ok := m.metaCache.Load(appID); ok {
		c := v.(cachedAppMeta)
		age := time.Since(c.at)
		if age < appMetaStale {
			if age >= appMetaTTL {
				m.refreshMeta(appID, c.at)
			}
			meta := c.meta
			meta.Modes = append([]AppMode(nil), c.meta.Modes...)
			return &meta, nil
		}
	}
	meta, err := m.readMeta(ctx, appID)
	if err != nil {
		return nil, err
	}
	m.storeMeta(appID, meta)
	return meta, nil
}

func (m *gormManager) readMeta(ctx context.Context, appID string) (*App, error) {
	var row models.App
	if err := m.cfg.DB.WithContext(ctx).First(&row, "app_id = ?", appID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrAppNotFound
		}
		return nil, err
	}
	meta := metaFromRow(&row)
	m.enrichMeta(meta)
	return meta, nil
}

func (m *gormManager) storeMeta(appID string, meta *App) {
	cached := *meta
	cached.Modes = append([]AppMode(nil), meta.Modes...)
	m.metaCache.Store(appID, cachedAppMeta{meta: cached, at: time.Now()})
}

func (m *gormManager) refreshMeta(appID string, seen time.Time) {
	if _, busy := m.metaRefreshing.LoadOrStore(appID, struct{}{}); busy {
		return
	}
	go safego.Run("appmgr.refresh_meta", func() {
		defer m.metaRefreshing.Delete(appID)
		ctx, cancel := context.WithTimeout(persistdb.Background(context.Background()), 5*time.Second)
		defer cancel()
		meta, err := m.readMeta(ctx, appID)
		v, ok := m.metaCache.Load(appID)
		if !ok || !v.(cachedAppMeta).at.Equal(seen) {
			return
		}
		if err != nil {
			m.metaCache.Delete(appID)
			return
		}
		m.storeMeta(appID, meta)
	})
}

// ForgetMeta drops the app's cached row, so a change written straight to it (a share with a team) is read at once.
func (m *gormManager) ForgetMeta(appID string) { m.metaCache.Delete(appID) }

func (m *gormManager) Get(ctx context.Context, appID string) (*RuntimeApp, error) {
	snap := m.readSnapshot()
	if ra, ok := snap.apps[appID]; ok {
		return ra, nil
	}
	var row models.App
	if err := m.cfg.DB.WithContext(ctx).First(&row, "app_id = ?", appID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrAppNotFound
		}
		return nil, err
	}
	if !row.Enabled {
		return nil, ErrAppDisabled
	}
	ra, err := m.loadFromDisk(&row)
	if err != nil {
		m.markBroken(appID, row.Version, err.Error())
		return nil, err
	}
	m.clearBroken(appID)
	m.swapSnapshot(appID, ra)
	return ra, nil
}

func (m *gormManager) GetManifest(ctx context.Context, appID string) (*schema.AppDefinition, error) {
	ra, err := m.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	return ra.Definition, nil
}

func (m *gormManager) installDeclared(ctx context.Context) error {
	for _, dir := range m.cfg.Install {
		if _, err := m.Install(ctx, dir, ""); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrDeclaredApp, dir, err)
		}
	}
	return nil
}

func (m *gormManager) Bootstrap(ctx context.Context) error {
	m.seedBuiltins(ctx)
	if err := m.installDeclared(ctx); err != nil {
		return err
	}

	var rows []models.App
	if err := m.cfg.DB.WithContext(ctx).Where("enabled = ?", true).Find(&rows).Error; err != nil {
		return fmt.Errorf("appmgr: bootstrap query: %w", err)
	}
	next := &snapshot{apps: make(map[string]*RuntimeApp, len(rows))}
	loaded := 0
	for i := range rows {
		row := &rows[i]
		ra, err := m.loadFromDisk(row)
		if err != nil && errors.Is(err, os.ErrNotExist) && m.hasSource(row.AppID) {
			if rerr := m.Reload(ctx, row.AppID); rerr == nil {
				m.cfg.Logger.Info("appmgr: rebuilt a missing app.frc from its source", slog.String("app_id", row.AppID))
				ra, err = m.loadFromDisk(row)
			} else {
				err = fmt.Errorf("%w (rebuild from source failed: %v)", err, rerr)
			}
		}
		if err != nil {
			m.cfg.Logger.Warn("appmgr: bootstrap skipped broken app",
				slog.String("app_id", row.AppID),
				slog.String("err", err.Error()),
			)
			m.markBroken(row.AppID, row.Version, err.Error())
			continue
		}
		m.clearBroken(row.AppID)
		next.apps[row.AppID] = ra
		loaded++
	}

	discovered := m.reconcileDiskApps(ctx, next)

	m.snap.Store(next)
	m.cfg.Logger.Info("appmgr: bootstrap done",
		slog.Int("enabled_in_db", len(rows)),
		slog.Int("discovered_on_disk", discovered),
		slog.Int("loaded", loaded+discovered),
	)
	return nil
}

func (m *gormManager) reconcileDiskApps(ctx context.Context, next *snapshot) int {
	if m.cfg.Root == "" {
		return 0
	}
	entries, err := os.ReadDir(m.cfg.Root)
	if err != nil {
		return 0
	}

	known := make(map[string]struct{})
	var ids []string
	if err := m.cfg.DB.WithContext(ctx).Model(&models.App{}).Pluck("app_id", &ids).Error; err == nil {
		for _, id := range ids {
			known[id] = struct{}{}
		}
	}

	now := time.Now().UTC()
	discovered := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		appID := e.Name()
		if _, ok := next.apps[appID]; ok {
			continue
		}
		if _, ok := known[appID]; ok {
			continue
		}

		f, err := os.Open(m.artifactPath(appID))
		if err != nil {
			continue
		}
		art, derr := codegen.Decode(f)
		_ = f.Close()
		if derr != nil {
			m.cfg.Logger.Warn("appmgr: skip undecodable disk app",
				slog.String("app_id", appID), slog.String("err", derr.Error()))
			continue
		}
		if art.Definition == nil || art.Definition.App.AppID != appID {
			continue
		}
		def := art.Definition

		row := models.App{
			AppID:       appID,
			Name:        firstNonEmpty(def.App.Name, appID),
			Version:     def.App.Version,
			Description: def.App.Description,
			Category:    string(def.App.Category),
			Author:      def.App.Author,
			Icon:        def.App.Icon,
			Color:       def.App.Color,
			Enabled:     true,
			InstalledAt: now,
			UpdatedAt:   now,
		}
		if err := m.cfg.DB.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "app_id"}},
			DoNothing: true,
		}).Create(&row).Error; err != nil {
			m.cfg.Logger.Warn("appmgr: disk app register failed",
				slog.String("app_id", appID), slog.String("err", err.Error()))
			continue
		}

		next.apps[appID] = &RuntimeApp{
			Meta:       metaFromRow(&row),
			Definition: def,
			BundleDir:  m.bundleDir(appID),
		}
		discovered++
		m.cfg.Logger.Info("appmgr: auto-loaded installed app from disk",
			slog.String("app_id", appID), slog.String("version", def.App.Version))
	}
	return discovered
}

func (m *gormManager) CheckUpdate(ctx context.Context, appID, userJWT string) (*UpdateInfo, error) {
	var row models.App
	if err := m.cfg.DB.WithContext(ctx).First(&row, "app_id = ?", appID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrAppNotFound
		}
		return nil, err
	}
	out := &UpdateInfo{AppID: appID, CurrentVersion: row.Version}
	client := m.hubClient()
	v, err := m.hubLatest(ctx, client, "fluxrt", appID, userJWT)
	if err != nil {
		m.cfg.Logger.Debug("appmgr: hub check-update miss",
			slog.String("app_id", appID), slog.String("err", err.Error()))
		return out, nil
	}
	out.LatestVersion = v
	out.UpdateAvailable = v != row.Version
	return out, nil
}

func (m *gormManager) loadFromDisk(row *models.App) (*RuntimeApp, error) {
	dir := m.bundleDir(row.AppID)
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("install dir missing: %w", err)
	}
	artifactFile := m.artifactPath(row.AppID)
	f, err := os.Open(artifactFile)
	if err != nil {
		return nil, fmt.Errorf("open app.frc: %w", err)
	}
	defer f.Close()
	art, err := codegen.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode app.frc: %w", err)
	}
	if art.Definition == nil {
		return nil, fmt.Errorf("app.frc has nil Definition")
	}
	if art.Definition.App.AppID != row.AppID {
		return nil, fmt.Errorf("app.frc app_id %q != row %q", art.Definition.App.AppID, row.AppID)
	}
	return &RuntimeApp{
		Meta:       metaFromRow(row),
		Definition: art.Definition,
		BundleDir:  dir,
	}, nil
}

var _ = http.MethodGet

func (m *gormManager) hasSource(appID string) bool {
	_, err := os.Stat(filepath.Join(m.bundleDir(appID), "app.yaml"))
	return err == nil
}
