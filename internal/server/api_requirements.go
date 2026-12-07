package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type requirementsResponse struct {
	AppID        string `json:"app_id"`
	Requirements any    `json:"requirements"`
}

func (d *Daemon) getRequirements(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	if !d.appVisibleGate(w, r, appID) {
		return
	}
	def, err := d.appMgr.GetManifest(r.Context(), appID)
	if err != nil {
		writeError(w, appMgrErrStatus(err), "manifest_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, requirementsResponse{
		AppID:        appID,
		Requirements: d.provisioner.Statuses(def.Requirements),
	})
}

func (d *Daemon) provisionRequirements(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	// A requirement is a binary that runs on this machine.
	if !d.mayActOnHost(r.Context()) {
		writeError(w, http.StatusForbidden, "admin_only", "fetching an app's tools is reserved to administrators")
		return
	}
	if !d.appVisibleGate(w, r, appID) {
		return
	}
	def, err := d.appMgr.GetManifest(r.Context(), appID)
	if err != nil {
		writeError(w, appMgrErrStatus(err), "manifest_failed", err.Error())
		return
	}
	d.provisioner.Provision(appID, def.Requirements)
	writeJSON(w, http.StatusOK, requirementsResponse{
		AppID:        appID,
		Requirements: d.provisioner.Statuses(def.Requirements),
	})
}

// provisionAppRequirements fetches whatever an app declares it needs, without
// waiting for anyone to ask.
//
// Provisioning used to happen only when the client POSTed to the endpoint
// above - and the dialog that would have done so is mounted on no screen. So a
// declared requirement was never fetched: the LaTeX app shipped with a
// perfectly good tectonic entry, tools/bin stayed empty on every machine, and
// the agent went hunting for a LaTeX engine across the disk before installing
// one by hand.
//
// Non-blocking: Provision queues and returns. A failure is logged, never fatal
// - an app without its tool still runs, it just does less.
func (d *Daemon) provisionAppRequirements(ctx context.Context, appID string) {
	if d.provisioner == nil || d.appMgr == nil {
		return
	}
	def, err := d.appMgr.GetManifest(ctx, appID)
	if err != nil || def == nil || len(def.Requirements) == 0 {
		return
	}
	d.provisioner.Provision(appID, def.Requirements)
}

// provisionInstalledApps catches up whatever is missing, so an app installed
// before this existed - or one whose download failed - is not stuck without its
// tools for ever.
func (d *Daemon) provisionInstalledApps(ctx context.Context) {
	if d.provisioner == nil || d.appMgr == nil {
		return
	}
	apps, err := d.appMgr.List(ctx, false)
	if err != nil {
		return
	}
	// On a server shared by several users, only the apps shipped with the daemon:
	// another app's tools are fetched when an administrator installs it or asks.
	for i := range apps {
		if ctx.Err() != nil {
			return
		}
		if d.jwtVerifier != nil && !strings.HasPrefix(apps[i].Source, "builtin://") {
			continue
		}
		d.provisionAppRequirements(ctx, apps[i].AppID)
	}
	d.logger.Info("provisioning: checked requirements for installed apps",
		slog.Int("apps", len(apps)))
}

// requirementsSettleDelay keeps the catch-up pass off the boot path: the daemon
// must answer requests immediately, and a tool nobody has asked for yet can
// wait a moment.
const requirementsSettleDelay = 20 * time.Second
