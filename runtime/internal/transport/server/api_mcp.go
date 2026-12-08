package server

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/mcpservers"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/mcp"
	"github.com/fluxrt/fluxrt/runtime/internal/transport/server/mcpoauth"
)

const managedMCPAppID = "@mcp-managed"

func (d *Daemon) mcpCatalogList(w http.ResponseWriter, r *http.Request) {
	if d.mcpHub != nil {
		if entries, err := d.mcpHub.Featured(r.Context()); err == nil && len(entries) > 0 {
			out := make([]mcp.CatalogInfo, 0, len(entries))
			for _, e := range entries {
				out = append(out, mcp.HubCatalogInfo(e))
			}
			writeJSON(w, http.StatusOK, map[string]any{"servers": out, "count": len(out), "source": "hub"})
			return
		}
	}
	entries := mcp.CatalogList()
	writeJSON(w, http.StatusOK, map[string]any{"servers": entries, "count": len(entries), "source": "static"})
}

func (d *Daemon) mcpCatalogGet(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if d.mcpHub != nil {
		if e, ok, err := d.mcpHub.FeaturedByID(r.Context(), id); err == nil && ok {
			writeJSON(w, http.StatusOK, mcp.HubCatalogInfo(e))
			return
		}
	}
	entry, ok := mcp.CatalogGet(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no catalog server "+id)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (d *Daemon) mcpSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		q = r.URL.Query().Get("query")
	}
	results := mcp.Search(r.Context(), q)
	writeJSON(w, http.StatusOK, map[string]any{
		"query":   q,
		"results": results,
		"count":   len(results),
	})
}

func (d *Daemon) mcpRegistryBrowse(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	cursor := r.URL.Query().Get("cursor")
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	if d.mcpHub != nil {
		if servers, next, err := d.mcpHub.RegistryBrowse(r.Context(), q, cursor, limit); err == nil {
			out := make([]mcp.SearchResult, 0, len(servers))
			for _, s := range servers {
				out = append(out, mcp.SearchResult{
					ServerID: s.ServerID, Name: s.Name, Description: s.Description,
					Source: "registry", Runtime: s.Runtime, Package: s.Package, Transport: s.Transport,
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{"results": out, "count": len(out), "next_cursor": next, "via": "hub"})
			return
		}
	}
	results, next := mcp.RegistryBrowse(r.Context(), q, cursor, limit)
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "count": len(results), "next_cursor": next, "via": "upstream"})
}

func (d *Daemon) mcpRequirements(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if d.mcpHub != nil {
		if e, ok, err := d.mcpHub.FeaturedByID(r.Context(), id); err == nil && ok {
			writeJSON(w, http.StatusOK, mcp.HubRequirements(e))
			return
		}
	}
	req, ok := mcp.Requirements(r.Context(), id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "no server "+id+" in catalog or registry")
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (d *Daemon) managedReady(w http.ResponseWriter) bool {
	if d.managedMCP == nil {
		writeError(w, http.StatusServiceUnavailable, "mcp_servers_unavailable", "managed MCP servers are not configured on this daemon")
		return false
	}
	return true
}

type mcpInstallReq struct {
	ServerID    string            `json:"server_id"`
	From        string            `json:"from"`
	DisplayName string            `json:"display_name"`
	Transport   string            `json:"transport"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	URL         string            `json:"url"`
	Env         map[string]string `json:"env"`
	Credentials map[string]string `json:"credentials"`
	Secrets     map[string]string `json:"secrets"`
	AuthType    string            `json:"auth_type"`
}

func (d *Daemon) mcpInstallServer(w http.ResponseWriter, r *http.Request) {
	if !d.managedReady(w) {
		return
	}
	var req mcpInstallReq
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if strings.TrimSpace(req.ServerID) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "server_id is required")
		return
	}
	userID := userIDOf(r.Context())

	custom := req.From == "custom" || (req.From == "" && (req.Command != "" || req.URL != ""))
	var spec mcpservers.Spec
	switch {
	case custom:
		spec = mcpservers.Spec{
			ServerID: req.ServerID, DisplayName: req.DisplayName, Source: "custom",
			Transport: req.Transport, Command: req.Command, Args: req.Args, URL: req.URL,
			Env: req.Env, Secrets: mergeStrMaps(req.Credentials, req.Secrets), AuthType: req.AuthType,
		}
	case req.From == "hub":
		if d.mcpHub == nil {
			writeError(w, http.StatusServiceUnavailable, "hub_unavailable", "the hub client is not configured")
			return
		}
		e, found, err := d.mcpHub.FeaturedByID(r.Context(), req.ServerID)
		if err != nil {
			writeError(w, http.StatusBadGateway, "hub_error", err.Error())
			return
		}
		if !found {
			writeError(w, http.StatusNotFound, "not_found", "hub has no featured server "+req.ServerID)
			return
		}
		res, ok := mcp.ResolveInstallHub(r.Context(), e, req.Credentials)
		if !ok {
			writeError(w, http.StatusUnprocessableEntity, "unresolvable", "hub entry "+req.ServerID+" could not be resolved")
			return
		}
		spec = mcpservers.Spec{
			ServerID: req.ServerID, DisplayName: firstNonEmptyStr(req.DisplayName, res.DisplayName), Source: "hub",
			Transport: res.Transport, Command: res.Command, Args: res.Args, URL: res.URL,
			Env: mergeStrMaps(res.Env, req.Env), Secrets: mergeStrMaps(res.Secrets, req.Secrets),
			AuthType: firstNonEmptyStr(req.AuthType, res.AuthType), Package: res.Package,
		}
	default:
		res, ok := mcp.ResolveInstall(r.Context(), req.ServerID, req.Credentials)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "no server "+req.ServerID+" in catalog or registry (pass command/url + from=custom for a raw spec)")
			return
		}
		spec = mcpservers.Spec{
			ServerID: req.ServerID, DisplayName: firstNonEmptyStr(req.DisplayName, res.DisplayName), Source: res.Source,
			Transport: res.Transport, Command: res.Command, Args: res.Args, URL: res.URL,
			Env: mergeStrMaps(res.Env, req.Env), Secrets: mergeStrMaps(res.Secrets, req.Secrets),
			AuthType: firstNonEmptyStr(req.AuthType, res.AuthType), Package: res.Package,
		}
	}

	server, err := d.managedMCP.Install(r.Context(), userID, spec)
	if err != nil {
		d.writeManagedErr(w, err)
		return
	}
	resp := map[string]any{"server": server, "requires_connect": server.AuthType == "oauth2"}
	if server.AuthType == "oauth2" {
		resp["connect_url"] = "/api/mcp/servers/" + server.ServerID + "/connect"
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (d *Daemon) mcpListServers(w http.ResponseWriter, r *http.Request) {
	if !d.managedReady(w) {
		return
	}
	servers, err := d.managedMCP.List(r.Context(), userIDOf(r.Context()))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": servers, "count": len(servers)})
}

func (d *Daemon) mcpGetServer(w http.ResponseWriter, r *http.Request) {
	if !d.managedReady(w) {
		return
	}
	server, found, err := d.managedMCP.Get(r.Context(), userIDOf(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "get_failed", err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "no managed server "+chi.URLParam(r, "id"))
		return
	}
	writeJSON(w, http.StatusOK, server)
}

type mcpUpdateReq struct {
	DisplayName *string            `json:"display_name"`
	Transport   *string            `json:"transport"`
	Command     *string            `json:"command"`
	Args        *[]string          `json:"args"`
	URL         *string            `json:"url"`
	Env         *map[string]string `json:"env"`
	Secrets     *map[string]string `json:"secrets"`
	AuthType    *string            `json:"auth_type"`
}

func (d *Daemon) mcpUpdateServer(w http.ResponseWriter, r *http.Request) {
	if !d.managedReady(w) {
		return
	}
	var req mcpUpdateReq
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	patch := mcpservers.Patch{
		DisplayName: req.DisplayName, Transport: req.Transport, Command: req.Command,
		Args: req.Args, URL: req.URL, Env: req.Env, Secrets: req.Secrets, AuthType: req.AuthType,
	}
	server, err := d.managedMCP.Update(r.Context(), userIDOf(r.Context()), chi.URLParam(r, "id"), patch)
	if err != nil {
		d.writeManagedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, server)
}

func (d *Daemon) mcpDeleteServer(w http.ResponseWriter, r *http.Request) {
	if !d.managedReady(w) {
		return
	}
	if err := d.managedMCP.Delete(r.Context(), userIDOf(r.Context()), chi.URLParam(r, "id")); err != nil {
		d.writeManagedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *Daemon) mcpTestServer(w http.ResponseWriter, r *http.Request) {
	if !d.managedReady(w) {
		return
	}
	view, secrets, found, err := d.managedMCP.Reveal(r.Context(), userIDOf(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reveal_failed", err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "no managed server "+chi.URLParam(r, "id"))
		return
	}
	probe := mcp.ProbeInput{
		Transport: view.Transport,
		Command:   view.Command,
		Args:      view.Args,
		URL:       view.URL,
		Env:       view.Env,
	}
	if view.Transport == "stdio" || view.Transport == "" {
		probe.Env = mergeStrMaps(view.Env, secrets)
	} else {
		probe.Headers = secrets
		if view.AuthType == "oauth2" {
			probe.Headers = mergeStrMaps(secrets, d.managedOAuthHeaders(r.Context(), userIDOf(r.Context()), view.URL))
		}
	}
	result := mcp.ProbeConfig(r.Context(), probe)
	status := http.StatusOK
	if !result.OK {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, result)
}

type mcpProbeDraft struct {
	Transport string            `json:"transport"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
	Timeout   float64           `json:"timeout"`
}

// resolveProbeInput normalizes+validates an unsaved server draft shared by
// mcpProbe and mcpProbeCall. Returns ok=false after writing the error itself.
func resolveProbeInput(w http.ResponseWriter, req mcpProbeDraft) (mcp.ProbeInput, bool) {
	transport := strings.TrimSpace(req.Transport)
	if transport == "" {
		if strings.TrimSpace(req.URL) != "" {
			transport = "streamable_http"
		} else {
			transport = "stdio"
		}
	}
	// Accept UI aliases.
	switch transport {
	case "streamable-http", "http":
		transport = "streamable_http"
	}
	if transport == "stdio" && strings.TrimSpace(req.Command) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "stdio probe requires command")
		return mcp.ProbeInput{}, false
	}
	if (transport == "sse" || transport == "streamable_http") && strings.TrimSpace(req.URL) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "http probe requires url")
		return mcp.ProbeInput{}, false
	}
	probe := mcp.ProbeInput{
		Transport: transport,
		Command:   strings.TrimSpace(req.Command),
		Args:      req.Args,
		Env:       req.Env,
		URL:       strings.TrimSpace(req.URL),
		Headers:   req.Headers,
	}
	if req.Timeout > 0 {
		probe.Timeout = time.Duration(req.Timeout * float64(time.Second))
	}
	return probe, true
}

// mcpProbe dials an ephemeral MCP config (builder probe-before-add).
// Does not touch the managed user store — body is the full transport draft.
func (d *Daemon) mcpProbe(w http.ResponseWriter, r *http.Request) {
	var req mcpProbeDraft
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	probe, ok := resolveProbeInput(w, req)
	if !ok {
		return
	}
	result := mcp.ProbeConfig(r.Context(), probe)
	status := http.StatusOK
	if !result.OK {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, result)
}

// mcpProbeCall dials the same unsaved draft and calls one real tool on it -
// lets a client try a tool before the server is ever saved to the app.
func (d *Daemon) mcpProbeCall(w http.ResponseWriter, r *http.Request) {
	var req struct {
		mcpProbeDraft
		Tool     string         `json:"tool"`
		ToolArgs map[string]any `json:"tool_args"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if strings.TrimSpace(req.Tool) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "tool is required")
		return
	}
	probe, ok := resolveProbeInput(w, req.mcpProbeDraft)
	if !ok {
		return
	}
	result := mcp.ProbeCallTool(r.Context(), mcp.ProbeCallInput{
		ProbeInput: probe,
		Tool:       strings.TrimSpace(req.Tool),
		ToolArgs:   req.ToolArgs,
	})
	status := http.StatusOK
	if !result.OK {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, result)
}

func (d *Daemon) mcpConnectServer(w http.ResponseWriter, r *http.Request) {
	if !d.managedReady(w) || !d.oauthReady(w) {
		return
	}
	userID := userIDOf(r.Context())
	id := chi.URLParam(r, "id")
	view, found, err := d.managedMCP.Get(r.Context(), userID, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "get_failed", err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "no managed server "+id)
		return
	}
	if view.AuthType != "oauth2" {
		writeError(w, http.StatusBadRequest, "not_oauth2", "server "+id+" is not an oauth2 server (auth_type="+view.AuthType+")")
		return
	}
	if view.URL == "" {
		writeError(w, http.StatusBadRequest, "no_url", "oauth2 server "+id+" has no URL to discover an authorization server from")
		return
	}
	cfg := &schema.MCPAuthConfig{Type: "oauth2"}
	ctx := mcpoauth.WithServerURL(r.Context(), view.URL)
	authURL, state, err := d.mcpOAuth.Authorize(ctx, cfg, userID, managedMCPAppID, id)
	if err != nil {
		writeError(w, http.StatusBadGateway, "authorize_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_url": authURL, "state": state, "server_id": id,
		"provider": d.mcpOAuth.ProviderKeyResolved(ctx, cfg, managedMCPAppID, id),
	})
}

func (d *Daemon) managedOAuthHeaders(ctx context.Context, userID, serverURL string) map[string]string {
	if d.mcpOAuth == nil || serverURL == "" {
		return nil
	}
	cfg := &schema.MCPAuthConfig{Type: "oauth2"}
	ctx = mcpoauth.WithServerURL(ctx, serverURL)
	ac := d.mcpOAuth.ListingAuthContext(ctx, cfg, userID, managedMCPAppID, "")
	if ac == nil || ac.Token == "" {
		return nil
	}
	scheme := ac.TokenType
	if scheme == "" {
		scheme = "Bearer"
	}
	return map[string]string{"Authorization": scheme + " " + ac.Token}
}

func (d *Daemon) writeManagedErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, mcpservers.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, mcpservers.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, mcpservers.ErrInvalidID), errors.Is(err, mcpservers.ErrInvalidSpec):
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
	}
}

func firstNonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func mergeStrMaps(base, over map[string]string) map[string]string {
	if len(base) == 0 && len(over) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(over))
	maps.Copy(out, base)
	maps.Copy(out, over)
	return out
}
