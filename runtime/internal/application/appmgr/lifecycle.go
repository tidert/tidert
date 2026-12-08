package appmgr

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/codegen"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func (m *gormManager) Enable(ctx context.Context, appID string) error {
	lock := m.lockFor(appID)
	lock.Lock()
	defer lock.Unlock()

	var row models.App
	if err := m.cfg.DB.WithContext(ctx).First(&row, "app_id = ?", appID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return ErrAppNotFound
		}
		return err
	}
	if !row.Enabled {
		row.Enabled = true
		row.UpdatedAt = time.Now().UTC()
		if err := m.cfg.DB.WithContext(ctx).Save(&row).Error; err != nil {
			return err
		}
	}

	ra, err := m.loadFromDisk(&row)
	if err != nil {
		return fmt.Errorf("appmgr: enable load: %w", err)
	}
	m.swapSnapshot(appID, ra)
	m.cfg.Logger.Info("appmgr: app enabled", slog.String("app_id", appID))
	return nil
}

func (m *gormManager) Disable(ctx context.Context, appID string) error {
	lock := m.lockFor(appID)
	lock.Lock()
	defer lock.Unlock()

	var row models.App
	if err := m.cfg.DB.WithContext(ctx).First(&row, "app_id = ?", appID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return ErrAppNotFound
		}
		return err
	}
	if row.Enabled {
		row.Enabled = false
		row.UpdatedAt = time.Now().UTC()
		if err := m.cfg.DB.WithContext(ctx).Save(&row).Error; err != nil {
			return err
		}
	}
	m.swapSnapshot(appID, nil)
	m.cfg.Logger.Info("appmgr: app disabled", slog.String("app_id", appID))
	return nil
}

func (m *gormManager) SetBYOK(ctx context.Context, appID string, enabled bool) error {
	lock := m.lockFor(appID)
	lock.Lock()
	defer lock.Unlock()

	var row models.App
	if err := m.cfg.DB.WithContext(ctx).First(&row, "app_id = ?", appID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return ErrAppNotFound
		}
		return err
	}

	// Pre-publish builder session (Origin studio/craft): the publisher
	// lock doesn't apply yet, there's no installer to protect. Everything
	// else (hub, local file, legacy empty) stays locked as before.
	isBuilderSession := row.Origin == OriginStudio || row.Origin == OriginCraft
	if !isBuilderSession {
		if ra, ok := m.readSnapshot().apps[appID]; ok && ra != nil {
			if !BYOKEditable(ra.Definition, !m.cfg.Cloud) {
				return ErrBYOKLocked
			}
		}
	}

	if row.BYOK == enabled {
		return nil
	}
	row.BYOK = enabled
	row.BYOKUserSet = true
	row.UpdatedAt = time.Now().UTC()
	if err := m.cfg.DB.WithContext(ctx).Save(&row).Error; err != nil {
		return err
	}

	if row.Enabled {
		ra, err := m.loadFromDisk(&row)
		if err != nil {
			return fmt.Errorf("appmgr: setbyok load: %w", err)
		}
		m.swapSnapshot(appID, ra)
	}

	m.cfg.Logger.Info("appmgr: app BYOK updated",
		slog.String("app_id", appID),
		slog.Bool("byok", enabled),
	)
	return nil
}

func (m *gormManager) SetDisplayName(ctx context.Context, appID, name string) error {
	name = strings.TrimSpace(name)
	lock := m.lockFor(appID)
	lock.Lock()
	defer lock.Unlock()

	var row models.App
	if err := m.cfg.DB.WithContext(ctx).First(&row, "app_id = ?", appID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return ErrAppNotFound
		}
		return err
	}
	if row.DisplayName == name {
		return nil
	}
	row.DisplayName = name
	row.UpdatedAt = time.Now().UTC()
	if err := m.cfg.DB.WithContext(ctx).Save(&row).Error; err != nil {
		return err
	}

	if row.Enabled {
		ra, err := m.loadFromDisk(&row)
		if err != nil {
			return fmt.Errorf("appmgr: setdisplayname load: %w", err)
		}
		m.swapSnapshot(appID, ra)
	}

	m.cfg.Logger.Info("appmgr: app display name updated",
		slog.String("app_id", appID),
		slog.String("display_name", name),
	)
	return nil
}

func (m *gormManager) Reload(ctx context.Context, appID string) error {
	lock := m.lockFor(appID)
	lock.Lock()
	defer lock.Unlock()

	var row models.App
	if err := m.cfg.DB.WithContext(ctx).First(&row, "app_id = ?", appID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return ErrAppNotFound
		}
		return err
	}
	dir := m.bundleDir(appID)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("appmgr: install dir missing for %q: %w", appID, err)
	}

	result, err := m.cfg.Compiler.Compile(dir)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCompileFailed, err)
	}
	if !result.OK() {
		errs := result.Diagnostics.Errors()
		msgs := make([]string, len(errs))
		for i, d := range errs {
			msgs[i] = fmt.Sprintf("%s [%s]", d.Message, d.Code)
		}
		return fmt.Errorf("%w: %s", ErrCompileFailed, strings.Join(msgs, "; "))
	}
	if result.Definition.App.AppID != appID {
		// app_id is IMMUTABLE. The bundle's app.yaml drifted (an agent edited it
		// against instructions, or a stale canvas save). Self-heal: pin app.yaml
		// back to the canonical id in place and recompile. Only reject if the id
		// line can't be located (never silently install under a wrong id).
		yamlPath := filepath.Join(dir, "app.yaml")
		if raw, rerr := os.ReadFile(yamlPath); rerr == nil {
			if pinned, changed, located := PinAppID(string(raw), appID); located && changed {
				if werr := os.WriteFile(yamlPath, []byte(pinned), 0o644); werr == nil {
					slog.Warn("appmgr: reload pinned drifted app_id back to canonical",
						"app_id", appID, "found", result.Definition.App.AppID)
					result, err = m.cfg.Compiler.Compile(dir)
					if err != nil {
						return fmt.Errorf("%w: %v", ErrCompileFailed, err)
					}
					if !result.OK() {
						return fmt.Errorf("%w: recompile after app_id pin failed", ErrCompileFailed)
					}
				}
			}
		}
		if result.Definition.App.AppID != appID {
			return fmt.Errorf("appmgr: reloaded yaml app_id=%q differs from row %q (app_id is immutable)",
				result.Definition.App.AppID, appID)
		}
	}
	artifact, err := m.cfg.Compiler.Build(result)
	if err != nil {
		return fmt.Errorf("appmgr: build artifact: %w", err)
	}
	artifactBytes, err := codegen.EncodeBytes(artifact)
	if err != nil {
		return fmt.Errorf("appmgr: encode artifact: %w", err)
	}
	if err := writeFileAtomic(m.artifactPath(appID), artifactBytes, 0o644); err != nil {
		return fmt.Errorf("appmgr: write artifact: %w", err)
	}

	row.Name = firstNonEmpty(result.Definition.App.Name, appID)
	row.ShortName = result.Definition.App.ShortName
	row.Version = result.Definition.App.Version
	row.Description = result.Definition.App.Description
	row.I18n = marshalAppI18n(result.Definition.App.I18n)
	row.Category = string(result.Definition.App.Category)
	row.Author = result.Definition.App.Author
	row.Icon = result.Definition.App.Icon
	row.Color = result.Definition.App.Color
	row.Hidden = result.Definition.App.Hidden
	row.UpdatedAt = time.Now().UTC()
	if err := m.cfg.DB.WithContext(ctx).Save(&row).Error; err != nil {
		return err
	}

	if row.Enabled {
		ra := &RuntimeApp{
			Meta:       metaFromRow(&row),
			Definition: artifact.Definition,
			BundleDir:  dir,
		}
		m.swapSnapshot(appID, ra)
	}
	m.cfg.Logger.Info("appmgr: app reloaded", slog.String("app_id", appID))
	return nil
}

var appScopedTables = []any{
	&models.UserModuleConfig{},
	&models.UserAppSecret{},
	&models.UserAppModelDefault{},
	&models.OAuthState{},
	&models.ModuleState{},
	&models.UserSkill{},
	&models.UserSnippet{},
}

func (m *gormManager) Uninstall(ctx context.Context, appID string, purge bool) error {
	lock := m.lockFor(appID)
	lock.Lock()
	defer lock.Unlock()

	err := m.cfg.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&models.App{}, "app_id = ?", appID).Error; err != nil {
			return err
		}
		for _, tbl := range appScopedTables {
			if err := tx.Where("app_id = ?", appID).Delete(tbl).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	dir := m.bundleDir(appID)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("appmgr: rm install dir: %w", err)
	}
	m.swapSnapshot(appID, nil)
	m.cfg.Logger.Info("appmgr: app uninstalled",
		slog.String("app_id", appID),
		slog.Bool("purge", purge),
	)
	return nil
}
