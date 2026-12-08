package appmgr

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gorm.io/gorm"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

//go:embed all:builtins
var builtinFS embed.FS

func HasBuiltin(name string) bool {
	return slices.Contains(builtinAppNames(), name)
}

func builtinAppNames() []string {
	entries, err := builtinFS.ReadDir("builtins")
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

func (m *gormManager) fetchBuiltin(name string) (string, error) {
	sub, err := fs.Sub(builtinFS, "builtins/"+name)
	if err != nil {
		return "", fmt.Errorf("%w: no built-in app %q", ErrBadSource, name)
	}
	if _, err := fs.Stat(sub, "app.yaml"); err != nil {
		return "", fmt.Errorf("%w: built-in %q has no app.yaml", ErrBadSource, name)
	}
	dir, err := os.MkdirTemp("", "fluxrt-builtin-"+name+"-*")
	if err != nil {
		return "", err
	}
	if err := copyEmbedTree(sub, dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// builtinNeedsRefresh reports a shipped app the desktop should reinstall.
//
// Desktop used to seed a built-in only when it was missing, so a machine that
// already had the apps stayed on whatever versions its first install brought -
// for good, however new the daemon it later ran. The server channel has always
// compared versions, which is why production looked current and a fresh release
// did not. An app the user deliberately installed from somewhere else keeps
// their choice; everything else follows the daemon it ships with.
func (m *gormManager) builtinNeedsRefresh(row *models.App, name string) bool {
	if src := strings.TrimSpace(row.Source); src != "" && !strings.HasPrefix(src, "builtin://") {
		return false
	}
	return row.Version != builtinVersion(name)
}

// normalizeBuiltinOwnership self-heals built-in visibility on every daemon
// start: a built-in is public and ownerless by definition, so an owner/team
// that ever slipped onto its row (e.g. a stray install under an account) would
// hide it from every other user — a new user then never sees chat. We clear it
// for the built-ins that still ship, so the fix needs no data migration.
func (m *gormManager) normalizeBuiltinOwnership(ctx context.Context) {
	names := builtinAppNames()
	if len(names) == 0 {
		return
	}
	sources := make([]string, len(names))
	for i, n := range names {
		sources[i] = "builtin://" + n
	}
	res := m.cfg.DB.WithContext(ctx).Model(&models.App{}).
		Where("source IN ? AND COALESCE(owner_user_id, '') <> ''", sources).
		Updates(map[string]any{"owner_user_id": "", "team_id": ""})
	m.metaCache.Clear()
	if res.Error != nil {
		m.cfg.Logger.Warn("appmgr: normalize builtin ownership failed", slog.String("err", res.Error.Error()))
		return
	}
	if res.RowsAffected > 0 {
		m.cfg.Logger.Info("appmgr: cleared stray owner on built-in apps (now public)",
			slog.Int64("count", res.RowsAffected))
	}
}

func (m *gormManager) seedsBuiltin(name string) bool {
	if m.cfg.Builtins == nil {
		return true
	}
	return slices.Contains(*m.cfg.Builtins, name)
}

func (m *gormManager) seedBuiltins(ctx context.Context) {
	// A built-in must never be owned by an account — clear any stray owner first,
	// every start, so chat/etc. stay visible to every user with no migration.
	m.normalizeBuiltinOwnership(ctx)
	// Prod/cloud must reinstall when the embedded builtin version changes;
	// otherwise web/dist stays forever on the first install.
	if m.cfg.Channel == "server" || m.cfg.Cloud {
		m.seedServerChannel(ctx)
		return
	}
	for _, name := range builtinAppNames() {
		if !m.seedsBuiltin(name) {
			continue
		}
		var existing models.App
		err := m.cfg.DB.WithContext(ctx).Where("app_id = ?", name).First(&existing).Error
		if err == nil && !m.builtinNeedsRefresh(&existing, name) {
			continue
		}
		if err != nil && err != gorm.ErrRecordNotFound {
			continue
		}
		if _, err := m.Install(ctx, "builtin://"+name, ""); err != nil {
			m.cfg.Logger.Warn("appmgr: built-in seed failed", slog.String("app", name), slog.String("err", err.Error()))
			continue
		}
		m.cfg.Logger.Info("appmgr: seeded built-in app", slog.String("app", name),
			slog.String("version", builtinVersion(name)))
	}
}

func (m *gormManager) seedServerChannel(ctx context.Context) {
	routing := loadChannels()
	for _, name := range builtinAppNames() {
		if !routing[name].Server || !m.seedsBuiltin(name) {
			continue
		}
		if routing[name].Provision == "hub" {
			continue
		}
		var existing models.App
		err := m.cfg.DB.WithContext(ctx).Where("app_id = ?", name).First(&existing).Error
		if err == nil && existing.Version == builtinVersion(name) {
			continue
		}
		if _, err := m.Install(ctx, "builtin://"+name, ""); err != nil {
			m.cfg.Logger.Warn("appmgr: server built-in seed failed", slog.String("app", name), slog.String("err", err.Error()))
			continue
		}
		m.cfg.Logger.Info("appmgr: seeded/updated server built-in", slog.String("app", name))
	}
}

func copyEmbedTree(src fs.FS, dst string) error {
	return fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, p)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
