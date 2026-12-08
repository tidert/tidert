package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/credentials"
)

func (d *Daemon) credsReady(w http.ResponseWriter) bool {
	if d.creds == nil {
		writeError(w, http.StatusServiceUnavailable, "vault_unavailable",
			"credential vault unavailable (server key missing)")
		return false
	}
	return true
}

func (d *Daemon) credentialsList(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	provider := r.URL.Query().Get("provider")
	rows, err := d.creds.List(r.Context(), userIDOf(r.Context()), provider)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"credentials": rows, "count": len(rows)})
}

type credCreateRequest struct {
	ProviderName string            `json:"provider_name"`
	ProviderType string            `json:"provider_type"`
	Label        string            `json:"label"`
	Name         string            `json:"name"`
	Fields       map[string]string `json:"fields"`
}

func (d *Daemon) credentialsCreate(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	var req credCreateRequest
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.ProviderName == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "provider_name is required")
		return
	}
	if len(req.Fields) == 0 && !credentials.HasFieldDefaults(req.ProviderName) {
		writeError(w, http.StatusBadRequest, "bad_request", "fields is required")
		return
	}
	view, err := d.creds.Create(r.Context(), userIDOf(r.Context()), credentials.CreateInput{
		ProviderName: req.ProviderName,
		ProviderType: req.ProviderType,
		Label:        req.Label,
		Name:         req.Name,
		Fields:       req.Fields,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "create_failed", err.Error())
		return
	}
	d.credResolver.Invalidate(userIDOf(r.Context()))
	writeJSON(w, http.StatusOK, view)
}

type credUpdateRequest struct {
	Label  *string           `json:"label"`
	Fields map[string]string `json:"fields"`
}

func (d *Daemon) credentialsUpdate(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	var req credUpdateRequest
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	view, err := d.creds.Update(r.Context(), userIDOf(r.Context()), chi.URLParam(r, "id"), req.Label, req.Fields)
	if errors.Is(err, credentials.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "credential not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "update_failed", err.Error())
		return
	}
	d.credResolver.Invalidate(userIDOf(r.Context()))
	writeJSON(w, http.StatusOK, view)
}

func (d *Daemon) credentialsDelete(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	err := d.creds.Delete(r.Context(), userIDOf(r.Context()), chi.URLParam(r, "id"))
	if errors.Is(err, credentials.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "credential not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	d.credResolver.Invalidate(userIDOf(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (d *Daemon) credentialsProviders(w http.ResponseWriter, r *http.Request) {
	cat := credentials.Catalog()
	writeJSON(w, http.StatusOK, map[string]any{"providers": cat, "count": len(cat)})
}

func (d *Daemon) credentialsModels(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	list, offline := d.creds.ListUserModelsWithOffline(r.Context(), userIDOf(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"models": list, "count": len(list), "offline_providers": offline})
}

func (d *Daemon) credentialsGrants(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"grants": []any{}, "count": 0})
}

type credTestRequest struct {
	ProviderName string            `json:"provider_name"`
	ProviderType string            `json:"provider_type"`
	Fields       map[string]string `json:"fields"`
}

func (d *Daemon) credentialsTest(w http.ResponseWriter, r *http.Request) {
	var req credTestRequest
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	res := credentials.RunTest(r.Context(), req.ProviderName, req.Fields)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         res.OK,
		"detail":     res.Detail,
		"latency_ms": res.LatencyMS,
	})
}

func (d *Daemon) credentialsRefresh(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	res, err := d.creds.Verify(r.Context(), userIDOf(r.Context()), chi.URLParam(r, "id"))
	if errors.Is(err, credentials.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "credential not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "refresh_failed", err.Error())
		return
	}
	status := "valid"
	if !res.OK {
		status = "invalid"
	}
	// No live test for this provider is not evidence against the credential.
	// Report what we already know instead of condemning it on no evidence.
	if res.Untestable {
		status = "valid"
		if cur, err := d.creds.Get(r.Context(), userIDOf(r.Context()), chi.URLParam(r, "id")); err == nil && cur != nil && cur.Status != "" {
			status = cur.Status
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         res.OK,
		"untestable": res.Untestable,
		"detail":     res.Detail,
		"latency_ms": res.LatencyMS,
		"status":     status,
	})
}

func (d *Daemon) credentialsCopilotStart(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	flow, err := d.creds.CopilotStart(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "copilot_start_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, flow.Public())
}

func (d *Daemon) credentialsCopilotStatus(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	state := r.URL.Query().Get("state")
	if state == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "state is required")
		return
	}
	flow, err := d.creds.CopilotPoll(r.Context(), userIDOf(r.Context()), state)
	if errors.Is(err, credentials.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "unknown or expired device flow")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "copilot_poll_failed", err.Error())
		return
	}
	if flow.CredentialID != "" {
		d.credResolver.Invalidate(userIDOf(r.Context()))
	}
	writeJSON(w, http.StatusOK, flow.Public())
}

func (d *Daemon) credentialsCopilotModels(w http.ResponseWriter, r *http.Request) {
	if !d.credsReady(w) {
		return
	}
	id, models, err := d.creds.CopilotModels(r.Context(), userIDOf(r.Context()), r.URL.Query().Get("credential_id"))
	if errors.Is(err, credentials.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found",
			"no github_copilot credential in your vault — run the device flow first")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "copilot_models_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"credential_id": id,
		"models":        models,
		"count":         len(models),
	})
}
