package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Connector Hub proxy.
//
// The browser must never hold the Hub's service secret, and the Hub must know
// which user is acting. The daemon is the right broker: it already authenticates
// the user (JWT -> userIDOf) and holds the shared secret. Each handler is a thin,
// STATELESS pass-through — it adds the caller's identity and the secret, forwards
// to the Hub, and returns the Hub's answer. No per-daemon state, so it is correct
// with many daemon instances (a user is always bound to one instance anyway).

func connectorsHubBase() string {
	return strings.TrimRight(os.Getenv("FLUXRT_CONNECTORS_URL"), "/")
}

// hubProxy issues a request to the Hub with the service secret, returning the
// raw body + status so the daemon stays a transparent pass-through.
func hubProxy(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	secret := strings.TrimSpace(os.Getenv("FLUXRT_CONNECTORS_SECRET"))
	if secret == "" || connectorsHubBase() == "" {
		return 0, nil, fmt.Errorf("no connector hub is configured (FLUXRT_CONNECTORS_URL, FLUXRT_CONNECTORS_SECRET)")
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var rdr io.Reader
	if body != nil {
		rdr = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(cctx, method, connectorsHubBase()+path, rdr)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Runtime-Service-Token", secret)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return resp.StatusCode, data, err
}

func passthrough(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", "application/json")
	if status == 0 {
		status = http.StatusBadGateway
	}
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// GET /api/connectors?app_id=...  -> Hub /connectors?user_id=&app_id=
// Catalogue + per-(user,app) state (connected / associated / usable).
func (d *Daemon) connectorsList(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	// A visitor of a project using the creator's accounts has nothing to connect.
	if e := embedUserOf(r.Context()); e != nil && e.Connectors != "visitor" {
		writeJSON(w, http.StatusOK, map[string]any{"connectors": []any{}})
		return
	}
	q := url.Values{}
	q.Set("user_id", userID)
	setConnectorAccounts(q, userID)
	if app := strings.TrimSpace(r.URL.Query().Get("app_id")); app != "" {
		q.Set("app_id", app)
	}
	for _, k := range []string{"q", "cursor", "limit", "category"} {
		if v, ok := r.URL.Query()[k]; ok {
			q.Set(k, strings.TrimSpace(v[0]))
		}
	}
	st, data, err := hubProxy(r.Context(), http.MethodGet, "/connectors?"+q.Encode(), nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "hub_unavailable", err.Error())
		return
	}
	passthrough(w, st, data)
}

// GET /api/connectors/triggers?app_id=...  -> Hub /rpc/triggers/list
// The triggers armable for (user, app) — one per usable connector — so a client
// can offer "Gmail · New email" pickers. Same gate as tools (associated∩connected).
func (d *Daemon) connectorsTriggers(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	body, _ := json.Marshal(map[string]string{
		"user_id": userID,
		"app_id":  strings.TrimSpace(r.URL.Query().Get("app_id")),
	})
	st, data, err := hubProxy(r.Context(), http.MethodPost, "/rpc/triggers/list", body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "hub_unavailable", err.Error())
		return
	}
	passthrough(w, st, data)
}

// GET /api/connectors/connect?provider=...&app_id=...&return_to=...
// -> Hub /connect ; returns {authorize_url} for the browser to visit.
func (d *Daemon) connectorsConnect(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	provider := strings.TrimSpace(r.URL.Query().Get("provider"))
	if provider == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "provider required")
		return
	}
	q := url.Values{}
	q.Set("provider", provider)
	q.Set("user_id", userID)
	setConnectorAccounts(q, userID)
	if rt := strings.TrimSpace(r.URL.Query().Get("return_to")); rt != "" && d.ownReturnURL(rt) {
		q.Set("return_to", rt)
	}
	for _, k := range []string{"institution_id", "lang"} {
		if v := strings.TrimSpace(r.URL.Query().Get(k)); v != "" {
			q.Set(k, v)
		}
	}
	st, data, err := hubProxy(r.Context(), http.MethodGet, "/connect?"+q.Encode(), nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "hub_unavailable", err.Error())
		return
	}
	passthrough(w, st, data)
}

func (d *Daemon) connectorsBanks(w http.ResponseWriter, r *http.Request) {
	if userID := userIDOf(r.Context()); userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	country := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("country")))
	if len(country) != 2 {
		country = "FR"
	}
	st, data, err := hubProxy(r.Context(), http.MethodGet, "/banks?country="+url.QueryEscape(country), nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "hub_unavailable", err.Error())
		return
	}
	passthrough(w, st, data)
}

func (d *Daemon) connectorsConnectKey(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	var req struct {
		Provider string            `json:"provider"`
		Fields   map[string]string `json:"fields"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if strings.TrimSpace(req.Provider) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "provider required")
		return
	}
	// The key belongs to whoever connects: the person, or the end user of a
	// project that uses its visitors' own accounts.
	_, connectAs := connectorAccounts(userID)
	body, _ := json.Marshal(map[string]any{"provider": strings.TrimSpace(req.Provider), "user_id": connectAs, "fields": req.Fields})
	st, data, err := hubProxy(r.Context(), http.MethodPost, "/connect/key", body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "hub_unavailable", err.Error())
		return
	}
	passthrough(w, st, data)
}

// POST /api/connectors/disconnect {connector_id, app_id?}
// -> Hub /disconnect ; deletes THIS user's token for the connector's authGroup.
// Per-user only: it never removes the shared connector, never touches other users.
func (d *Daemon) connectorsDisconnect(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	var req struct {
		ConnectorID string `json:"connector_id"`
		AppID       string `json:"app_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if strings.TrimSpace(req.ConnectorID) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "connector_id required")
		return
	}
	q := url.Values{}
	q.Set("provider", strings.TrimSpace(req.ConnectorID))
	q.Set("user_id", userID)
	setConnectorAccounts(q, userID)
	st, data, err := hubProxy(r.Context(), http.MethodPost, "/disconnect?"+q.Encode(), nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "hub_unavailable", err.Error())
		return
	}
	// Token gone → the user's connection state changed; drop the cached tool set.
	if st >= 200 && st < 300 && strings.TrimSpace(req.AppID) != "" {
		d.hubToolCat.Invalidate(req.AppID, userID)
	}
	passthrough(w, st, data)
}

// POST|DELETE /api/connectors/associate {app_id, connector_id}
// -> Hub POST|DELETE /associations. Enables/disables a connector for (user,app).
func (d *Daemon) connectorsAssociate(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in required")
		return
	}
	var req struct {
		AppID       string `json:"app_id"`
		ConnectorID string `json:"connector_id"`
		// Optional: a specific service group ("gmail", "drive"…). Omitted =
		// the whole connector (all services).
		Service string `json:"service"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.AppID == "" || req.ConnectorID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "app_id and connector_id required")
		return
	}
	payload := map[string]string{
		"user_id":      userID,
		"app_id":       req.AppID,
		"connector_id": req.ConnectorID,
	}
	if req.Service != "" {
		payload["service"] = req.Service
	}
	body, _ := json.Marshal(payload)
	st, data, err := hubProxy(r.Context(), r.Method, "/associations", body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "hub_unavailable", err.Error())
		return
	}
	// Association changed → drop the cached tool set so the next turn sees it now.
	if st >= 200 && st < 300 {
		d.hubToolCat.Invalidate(req.AppID, userID)
	}
	passthrough(w, st, data)
}

func setConnectorAccounts(q url.Values, userID string) {
	associate, connect := connectorAccounts(userID)
	if associate != userID {
		q.Set("associate_as", associate)
	}
	if connect != userID {
		q.Set("connect_as", connect)
	}
}

func (d *Daemon) ownReturnURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	if u.Scheme != "https" || d.cfg == nil {
		return false
	}
	for _, base := range []string{d.cfg.Server.WebBaseURL, d.cfg.Server.PublicBaseURL} {
		b, err := url.Parse(strings.TrimSpace(base))
		if err != nil || b.Hostname() == "" {
			continue
		}
		own := strings.ToLower(b.Hostname())
		if host == own || strings.HasSuffix(host, "."+own) {
			return true
		}
	}
	return false
}
