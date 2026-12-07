package appmgr

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"
)

const hubProvisionPublisher = "fluxrt"

func (m *gormManager) ReconcileHubApps(ctx context.Context) {
	apps := hubProvisionedApps()
	for _, name := range m.cfg.HubProvision {
		if !slices.Contains(apps, name) {
			apps = append(apps, name)
		}
	}
	if len(apps) == 0 {
		return
	}
	client := &http.Client{Timeout: 30 * time.Second}
	for _, name := range apps {
		if ctx.Err() != nil {
			return
		}
		latest, err := m.hubLatest(ctx, client, hubProvisionPublisher, name, "")
		if err != nil {
			m.cfg.Logger.Warn("appmgr: hub provision — resolve latest failed",
				slog.String("app", name), slog.String("err", err.Error()))
			continue
		}
		if cur, err := m.GetApp(ctx, name); err == nil && cur != nil && cur.Version == latest {
			continue
		}
		source := "hub://" + hubProvisionPublisher + "/" + name
		if _, err := m.Install(ctx, source, ""); err != nil {
			m.cfg.Logger.Warn("appmgr: hub provision — install failed",
				slog.String("app", name), slog.String("source", source), slog.String("err", err.Error()))
			continue
		}
		m.cfg.Logger.Info("appmgr: provisioned server app from hub",
			slog.String("app", name), slog.String("version", latest))
	}
}
