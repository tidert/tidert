package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	bgchannels "github.com/fluxrt/fluxrt/runtime/internal/application/background/channels"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/processor"
	"github.com/fluxrt/fluxrt/runtime/internal/application/background/service"
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

var perUserConnectionAdapters = map[string]bool{
	"telegram": true,
	"discord":  true,
}

func derivedConnectionProvider(template, userID string) string {
	return template + ":" + userID
}

// ownsConnection says whether a provider is a connection derived for this
// user. The whole id after the template must match: a user id can itself hold
// a colon ("myapp:alice").
func ownsConnection(provider, userID string) bool {
	_, owner, derived := strings.Cut(provider, ":")
	return derived && owner == userID
}

type createConnectionRequest struct {
	Provider     string `json:"provider"`
	CredentialID string `json:"credential_id"`
}

func (d *Daemon) createAppConnection(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	app, err := d.appMgr.GetApp(r.Context(), appID)
	if err != nil {
		writeError(w, appMgrErrStatus(err), "app_not_found", err.Error())
		return
	}
	if !d.canBindOwnConnection(r.Context(), app) {
		if err := d.ensureJoined(r.Context(), app, userID); err != nil {
			writeError(w, http.StatusForbidden, "forbidden", "this app is not open to connections from you")
			return
		}
	}
	var req createConnectionRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.Provider == "" || req.CredentialID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "provider and credential_id are required")
		return
	}

	def, err := d.appMgr.GetManifest(r.Context(), appID)
	if err != nil || def == nil || def.Tools == nil {
		writeError(w, http.StatusNotFound, "app_not_found", "manifest unavailable")
		return
	}
	chMod, ok := def.Tools.Modules["channels"]
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "app has no channel providers")
		return
	}
	cfgRaw, ok := chMod.Config["providers"]
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "app has no channel providers")
		return
	}
	b, err := json.Marshal(map[string]any{"providers": cfgRaw})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "compile_failed", err.Error())
		return
	}
	var chanCfg bgchannels.ModuleConfig
	if err := json.Unmarshal(b, &chanCfg); err != nil {
		writeError(w, http.StatusInternalServerError, "compile_failed", err.Error())
		return
	}
	chanCfg.Normalize()

	tmpl, ok := chanCfg.Providers[req.Provider]
	if !ok || !tmpl.IsEnabled() {
		writeError(w, http.StatusNotFound, "provider_not_found", "no such channel provider on this app")
		return
	}
	if tmpl.Credential.Scope != schema.CredScopePerUser {
		writeError(w, http.StatusBadRequest, "not_connectable",
			"this provider is not open for individual connections")
		return
	}
	if !perUserConnectionAdapters[tmpl.Adapter] {
		writeError(w, http.StatusBadRequest, "not_connectable",
			"per-user connections are not supported for this adapter yet")
		return
	}

	if d.creds == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "credential vault not ready")
		return
	}
	cred, err := d.creds.Get(r.Context(), userID, req.CredentialID)
	if err != nil || cred == nil {
		writeError(w, http.StatusNotFound, "credential_not_found", "credential not found in your vault")
		return
	}
	wantProvider := firstNonEmptyStr(tmpl.Credential.Provider, tmpl.Adapter)
	if cred.ProviderName != wantProvider {
		writeError(w, http.StatusBadRequest, "credential_mismatch",
			"that credential is not a "+wantProvider+" credential")
		return
	}

	derived := derivedConnectionProvider(req.Provider, userID)
	if d.opsHasTrigger(r.Context(), appID, derived) {
		writeError(w, http.StatusConflict, "already_connected", "you already have a connection for this provider")
		return
	}

	apiKeyVal, _, ok := d.credResolver.LookupByID(r.Context(), userID, req.CredentialID)
	if !ok || apiKeyVal == "" {
		writeError(w, http.StatusBadRequest, "credential_unusable", "could not resolve that credential")
		return
	}

	act := tmpl.Activation
	if act.Session == "" {
		act.Session = bgchannels.SessionPerEvent
	}
	if act.Reply == "" {
		act.Reply = bgchannels.ReplyNone
	}
	act.Owner = userID

	cfg := injectChannelCredential(tmpl.Config, tmpl.Adapter, apiKeyVal)

	accessToken := bearerToken(r)
	bgAPIKey := d.ensureBackgroundAPIKey(userID, accessToken)
	refresh, _ := d.ensureSecretStore().get(userID, bgAuthApp, bgAuthKey)

	pushReq := service.CreateTriggerRequest{
		AppID:        appID,
		Provider:     derived,
		Adapter:      tmpl.Adapter,
		Config:       cfg,
		Activation:   &act,
		Owner:        userID,
		BoundUserID:  userID,
		CredentialID: req.CredentialID,
		RefreshToken: refresh,
		APIKey:       bgAPIKey,
		TestOnly:     app.Visibility == "debug",
	}
	if !d.opsPushTrigger(r.Context(), pushReq) {
		writeError(w, http.StatusBadGateway, "background_unavailable", "could not arm the connection")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"app_id":   appID,
		"provider": derived,
		"adapter":  tmpl.Adapter,
		"created":  true,
	})
}

func (d *Daemon) deleteAppConnection(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	provider := chi.URLParam(r, "provider")
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	if !ownsConnection(provider, userID) {
		app, err := d.appMgr.GetApp(r.Context(), appID)
		if err != nil || !d.canReadAppSource(r.Context(), app) {
			writeError(w, http.StatusForbidden, "forbidden", "not your connection")
			return
		}
	}
	id := processor.TriggerID(appID, provider)
	if !d.opsSetEnabled(r.Context(), id, false) {
		writeError(w, http.StatusBadGateway, "background_unavailable", "could not revoke the connection")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app_id": appID, "provider": provider, "revoked": true})
}

func (d *Daemon) opsBaseAndToken() (string, string) {
	base := strings.TrimRight(d.cfg.Background.OpsURL, "/")
	tok := strings.TrimSpace(d.cfg.Background.OpsToken)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("FLUXRT_BG_OPS_TOKEN"))
	}
	return base, tok
}

func (d *Daemon) opsHasTrigger(ctx context.Context, appID, provider string) bool {
	base, tok := d.opsBaseAndToken()
	if base == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/ops/triggers?app="+appID, nil)
	if err != nil {
		return false
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var env struct {
		Triggers []struct {
			Provider string `json:"provider"`
			Enabled  bool   `json:"enabled"`
		} `json:"triggers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return false
	}
	for _, t := range env.Triggers {
		if t.Provider == provider && t.Enabled {
			return true
		}
	}
	return false
}

func (d *Daemon) opsPushTrigger(ctx context.Context, req service.CreateTriggerRequest) bool {
	base, tok := d.opsBaseAndToken()
	if base == "" {
		return false
	}
	body, err := json.Marshal(req)
	if err != nil {
		return false
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/ops/triggers", bytes.NewReader(body))
	if err != nil {
		return false
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode < 300
}

func (d *Daemon) opsSetEnabled(ctx context.Context, triggerID string, enabled bool) bool {
	base, tok := d.opsBaseAndToken()
	if base == "" {
		return false
	}
	action := "disable"
	if enabled {
		action = "enable"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/ops/triggers/"+triggerID+"/"+action, nil)
	if err != nil {
		return false
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 300
}
