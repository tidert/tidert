package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/application/appmgr"
	bgchannels "github.com/tidert/tidert/runtime/internal/application/background/channels"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

type credManifestAvailable struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ProviderName string `json:"provider_name"`
	Scope        string `json:"scope"`
}

type credManifestEntry struct {
	Block                string                  `json:"block"`
	SlotID               string                  `json:"slot_id"`
	Label                string                  `json:"label"`
	HandlerTypes         []string                `json:"handler_types"`
	ProvidersAccepted    []string                `json:"providers_accepted"`
	ScopesPreferred      []string                `json:"scopes_preferred"`
	ScopesAllowed        []string                `json:"scopes_allowed"`
	Required             bool                    `json:"required"`
	Help                 string                  `json:"help"`
	Ref                  *string                 `json:"ref"`
	RefScope             *string                 `json:"ref_scope"`
	RefProvider          *string                 `json:"ref_provider"`
	Resolved             bool                    `json:"resolved"`
	ResolvedCredentialID *string                 `json:"resolved_credential_id"`
	ResolvedStatus       *string                 `json:"resolved_status"`
	ResolutionError      *string                 `json:"resolution_error"`
	Available            []credManifestAvailable `json:"available"`
}

type credManifestPayload struct {
	AppID  string  `json:"app_id"`
	UserID *string `json:"user_id"`
	// IsOwner gates reading the bundle SOURCE (owner/admin only).
	IsOwner bool `json:"is_owner"`
	// CanConfigure gates configuring THIS user's own instance — secrets,
	// connectors, the webhook setup. All of that is per-user (keyed on userID),
	// so every signed-in user may do it, including on a shared built-in they do
	// not own. Without this the setup UI was hidden for anyone but the owner,
	// leaving a shared built-in impossible to configure or test.
	CanConfigure        bool                `json:"can_configure"`
	Entries             []credManifestEntry `json:"entries"`
	AllRequiredResolved bool                `json:"all_required_resolved"`
	MissingRequired     []string            `json:"missing_required"`
}

func (d *Daemon) credentialsManifest(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())

	app, err := d.appMgr.GetApp(r.Context(), appID)
	if err != nil {
		writeError(w, appMgrErrStatus(err), "app_not_found", err.Error())
		return
	}

	payload := credManifestPayload{
		AppID:           appID,
		Entries:         []credManifestEntry{},
		MissingRequired: []string{},
		IsOwner:         d.canReadAppSource(r.Context(), app),
	}
	if userID != "" && userID != "anonymous" {
		uid := userID
		payload.UserID = &uid
		// Per-user config is this signed-in user's own — allow it regardless of
		// bundle ownership.
		payload.CanConfigure = true
	}

	def, err := d.appMgr.GetManifest(r.Context(), appID)
	if err == nil && def != nil && def.Tools != nil {
		if chMod, ok := def.Tools.Modules["channels"]; ok {
			if cfgRaw, ok := chMod.Config["providers"]; ok {
				for name, pc := range decodeChannelProviders(cfgRaw) {
					if pc.Credential.Scope != schema.CredScopePerUser {
						continue
					}
					if !perUserConnectionAdapters[pc.Adapter] {
						continue
					}
					payload.Entries = append(payload.Entries,
						d.buildChannelCredEntry(r.Context(), app, name, pc, userID))
				}
			}
		}
	}

	payload.AllRequiredResolved = true
	for _, e := range payload.Entries {
		if e.Required && !e.Resolved {
			payload.AllRequiredResolved = false
			payload.MissingRequired = append(payload.MissingRequired, e.SlotID)
		}
	}

	writeJSON(w, http.StatusOK, payload)
}

func decodeChannelProviders(raw any) map[string]bgchannels.ProviderConfig {
	b, err := json.Marshal(map[string]any{"providers": raw})
	if err != nil {
		return nil
	}
	var cfg bgchannels.ModuleConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil
	}
	cfg.Normalize()
	return cfg.Providers
}

func (d *Daemon) buildChannelCredEntry(
	ctx context.Context, app *appmgr.App, providerName string, pc bgchannels.ProviderConfig, userID string,
) credManifestEntry {
	wantProvider := firstNonEmptyStr(pc.Credential.Provider, pc.Adapter)
	scope := string(pc.Credential.Scope)
	adapterLabel := pc.Adapter
	if len(adapterLabel) > 0 {
		adapterLabel = strings.ToUpper(adapterLabel[:1]) + adapterLabel[1:]
	}
	entry := credManifestEntry{
		Block:             "channels." + providerName,
		SlotID:            providerName,
		Label:             adapterLabel + " (" + providerName + ")",
		HandlerTypes:      []string{pc.Adapter},
		ProvidersAccepted: []string{wantProvider},
		ScopesPreferred:   []string{"per_user"},
		ScopesAllowed:     []string{"per_user"},
		Required:          false,
		Help:              "Connect your own " + wantProvider + " account so this app runs under your identity, not the creator's.",
		RefScope:          &scope,
		RefProvider:       &wantProvider,
		Available:         []credManifestAvailable{},
	}

	if userID == "" || userID == "anonymous" {
		return entry
	}

	derived := derivedConnectionProvider(providerName, userID)
	if credID, ok := d.opsResolvedCredential(ctx, app.AppID, derived); ok {
		entry.Resolved = true
		id := credID
		entry.ResolvedCredentialID = &id
		status := "connected"
		entry.ResolvedStatus = &status
	}

	if d.creds != nil {
		if list, err := d.creds.List(ctx, userID, wantProvider); err == nil {
			for _, c := range list {
				entry.Available = append(entry.Available, credManifestAvailable{
					ID: c.ID, Name: c.Name, ProviderName: c.ProviderName, Scope: c.Scope,
				})
			}
		}
	}

	return entry
}

func (d *Daemon) opsResolvedCredential(ctx context.Context, appID, provider string) (string, bool) {
	base, tok := d.opsBaseAndToken()
	if base == "" {
		return "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/ops/triggers?app="+appID, nil)
	if err != nil {
		return "", false
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var env struct {
		Triggers []struct {
			Provider     string `json:"provider"`
			Enabled      bool   `json:"enabled"`
			CredentialID string `json:"credential_id"`
		} `json:"triggers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return "", false
	}
	for _, t := range env.Triggers {
		if t.Provider == provider && t.Enabled {
			return t.CredentialID, true
		}
	}
	return "", false
}
