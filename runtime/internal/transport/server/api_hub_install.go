package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/application/appmgr"
)

// hubInstallRequest mirrors the web client's `InstallRequest`
// (src/models/hub.ts). `accept_permissions` is always false on the first
// call; the client re-POSTs with it set to true after the user confirms
// the `<PermissionsConsentDialog>`.
type hubInstallRequest struct {
	Publisher         string `json:"publisher"`
	PackageID         string `json:"package_id"`
	Version           string `json:"version"`
	Scope             string `json:"scope"`
	AcceptPermissions bool   `json:"accept_permissions"`
}

// hubInstallSuccess mirrors `InstallSuccess`.
type hubInstallSuccess struct {
	Installed bool   `json:"installed"`
	PackageID string `json:"package_id"`
	Version   string `json:"version"`
	Scope     string `json:"scope"`
	Deployed  bool   `json:"deployed"`
}

// hubPermissions mirrors `PermissionsRequiredError.permissions`.
type hubPermissions struct {
	RiskLevel        string   `json:"risk_level"`
	NetworkAccess    bool     `json:"network_access"`
	FilesystemAccess []string `json:"filesystem_access"`
	FilesystemScopes []string `json:"filesystem_scopes"`
	RequiresApproval []string `json:"requires_approval"`
}

func (p hubPermissions) needsConsent() bool {
	return p.NetworkAccess || len(p.FilesystemAccess) > 0 || len(p.RequiresApproval) > 0 ||
		(p.RiskLevel != "" && p.RiskLevel != "low")
}

// hubManifestPermissions is the subset of the Hub's package-detail response
// (GET /api/v1/packages/{publisher}/{package_id}) this handler reads to
// decide whether install needs consent. See fluxrt-hub's
// PackageDetailOut.manifest for the full shape.
type hubManifestPermissions struct {
	Manifest struct {
		Package struct {
			Permissions struct {
				RiskLevel        string   `json:"risk_level"`
				NetworkAccess    bool     `json:"network_access"`
				FilesystemAccess []string `json:"filesystem_access"`
				FilesystemScopes []string `json:"filesystem_scopes"`
			} `json:"permissions"`
		} `json:"package"`
	} `json:"manifest"`
}

func (d *Daemon) fetchHubPermissions(ctx context.Context, publisher, packageID, jwt string) (hubPermissions, error) {
	base := strings.TrimRight(d.cfg.Apps.Hub.URL, "/")
	if base == "" {
		return hubPermissions{}, errors.New("no app hub is configured (apps.hub.url)")
	}
	u := fmt.Sprintf("%s/api/v1/packages/%s/%s", base, url.PathEscape(publisher), url.PathEscape(packageID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return hubPermissions{}, err
	}
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	req.Header.Set("Accept", "application/json")

	timeout := d.cfg.Apps.Hub.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return hubPermissions{}, fmt.Errorf("%w: %v", appmgr.ErrHubFetch, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return hubPermissions{}, appmgr.ErrAppNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return hubPermissions{}, fmt.Errorf("%w: hub returned HTTP %d", appmgr.ErrHubFetch, resp.StatusCode)
	}

	var out hubManifestPermissions
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return hubPermissions{}, fmt.Errorf("%w: decode manifest: %v", appmgr.ErrHubFetch, err)
	}
	perm := out.Manifest.Package.Permissions
	return hubPermissions{
		RiskLevel:        perm.RiskLevel,
		NetworkAccess:    perm.NetworkAccess,
		FilesystemAccess: perm.FilesystemAccess,
		FilesystemScopes: perm.FilesystemScopes,
		// The Hub manifest doesn't currently track a separate "requires
		// approval" action list; network/filesystem access alone already
		// drive the consent gate above.
		RequiresApproval: nil,
	}, nil
}

// hubInstall installs a package from the Hub onto this desktop's local
// daemon: GET /api/v1/packages/{publisher}/{package_id} for its declared
// permissions, gate on consent exactly like a local install would, then
// reuse the same hub://-source install path the CLI/appmgr already use.
func (d *Daemon) hubInstall(w http.ResponseWriter, r *http.Request) {
	var req hubInstallRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.Publisher == "" || req.PackageID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "publisher and package_id required")
		return
	}
	if req.Scope == "" {
		req.Scope = "user"
	}

	jwt := bearerToken(r)

	if !req.AcceptPermissions {
		perms, err := d.fetchHubPermissions(r.Context(), req.Publisher, req.PackageID, jwt)
		if err != nil {
			writeError(w, appMgrErrStatus(err), "hub_fetch_failed", err.Error())
			return
		}
		if perms.needsConsent() {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":       "permissions_required",
				"package_id":  req.PackageID,
				"permissions": perms,
			})
			return
		}
	}

	source := fmt.Sprintf("hub://%s/%s", req.Publisher, req.PackageID)
	if req.Version != "" {
		source += "@" + req.Version
	}

	if d.appCompiler != nil {
		d.appCompiler.InvalidateCatalog()
	}
	app, err := d.appMgr.InstallWithOpts(r.Context(), source, jwt, appmgr.InstallOpts{
		Visibility:  appmgr.VisibilityProduction,
		OwnerUserID: userIDOf(r.Context()),
		Origin:      appmgr.OriginHub,
	})
	if err != nil {
		writeError(w, appMgrErrStatus(err), "install_failed", err.Error())
		return
	}
	d.forgetApp(app.AppID)
	go func(app *appmgr.App) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		d.pushTriggersToBackground(ctx, app, jwt)
	}(app)
	// A requirement is a binary that runs on this machine: only an
	// administrator's install fetches one.
	if d.mayActOnHost(r.Context()) {
		go func(appID string) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			d.provisionAppRequirements(ctx, appID)
		}(app.AppID)
	}

	writeJSON(w, http.StatusOK, hubInstallSuccess{
		Installed: true,
		PackageID: req.PackageID,
		Version:   app.Version,
		Scope:     req.Scope,
		Deployed:  true,
	})
}
