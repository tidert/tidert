// Package connector is the daemon's client + module for the standalone Connector
// Hub (FLUXRT_CONNECTORS_URL). The Hub owns connector definitions, per-user
// OAuth, tool execution and file staging; the daemon only forwards the acting
// identity and moves file bytes to/from the session workspace. This file is the
// transport only — pure HTTP, no runtime dependencies — so it can be tested in
// isolation.
package connector

import (
	"bytes"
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

// Client talks to the Hub's internal endpoints with the shared service secret.
type Client struct {
	base   string
	secret string
	http   *http.Client
}

// NewClient reads the Hub URL + secret from the environment. Returns (nil,false)
// when unconfigured, so the daemon can cleanly skip the module.
func NewClient() (*Client, bool) {
	base := strings.TrimRight(os.Getenv("FLUXRT_CONNECTORS_URL"), "/")
	secret := strings.TrimSpace(os.Getenv("FLUXRT_CONNECTORS_SECRET"))
	if base == "" || secret == "" {
		return nil, false
	}
	return &Client{base: base, secret: secret, http: &http.Client{Timeout: 5 * time.Minute}}, true
}

// ToolListItem mirrors the Hub's /rpc/tools/list entries.
type ToolListItem struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// FileHandle is the out-of-band file reference tools return / accept.
type FileHandle struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Mime     string `json:"mime"`
	Size     int64  `json:"size"`
}

// CallResult is the Hub's /rpc/tools/call response.
type CallResult struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, extraHeaders map[string]string) (int, []byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Runtime-Service-Token", c.secret)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return resp.StatusCode, data, err
}

// ListTools returns the tools usable for (userID, appID) — the Hub applies the
// associated∩connected gate, so this is already filtered to what the agent may use.
var AccountsFor = func(userID string) (associateAs, connectAs string) { return userID, userID }

func accountFields(userID string, into map[string]any) {
	associate, connect := AccountsFor(userID)
	if associate != userID {
		into["associate_as"] = associate
	}
	if connect != userID {
		into["connect_as"] = connect
	}
}

func (c *Client) ListTools(ctx context.Context, userID, appID string) ([]ToolListItem, error) {
	payload := map[string]any{"user_id": userID, "app_id": appID}
	accountFields(userID, payload)
	body, _ := json.Marshal(payload)
	st, data, err := c.do(ctx, http.MethodPost, "/rpc/tools/list", body, nil)
	if err != nil {
		return nil, err
	}
	if st != http.StatusOK {
		return nil, fmt.Errorf("hub tools/list HTTP %d: %s", st, truncate(data))
	}
	var out struct {
		Tools []ToolListItem `json:"tools"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}

// ConnectorState is the Hub's per-user, per-app usability of one connector.
type ConnectorState struct {
	Connected  bool `json:"connected"`
	Associated bool `json:"associated"`
	Usable     bool `json:"usable"`
}

// ConnectorItem is one connector in the Hub's /connectors listing.
type ConnectorItem struct {
	ID          string          `json:"id"`
	DisplayName string          `json:"displayName"`
	Description string          `json:"description"`
	Categories  []string        `json:"categories"`
	State       *ConnectorState `json:"state,omitempty"`
}

// Connectors lists connectors with their per-user, per-app state (connected,
// associated, usable) for (userID, appID). Used to resolve whether an app's
// declared required connectors are set up for this user (drives the setup form).
func (c *Client) Connectors(ctx context.Context, userID, appID string) ([]ConnectorItem, error) {
	q := url.Values{}
	if userID != "" {
		q.Set("user_id", userID)
	}
	if appID != "" {
		q.Set("app_id", appID)
	}
	st, data, err := c.do(ctx, http.MethodGet, "/connectors?"+q.Encode(), nil, nil)
	if err != nil {
		return nil, err
	}
	if st != http.StatusOK {
		return nil, fmt.Errorf("hub /connectors HTTP %d: %s", st, truncate(data))
	}
	var out struct {
		Connectors []ConnectorItem `json:"connectors"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out.Connectors, nil
}

// CallTool runs a tool on the Hub for (userID, appID). The Hub re-applies the
// gate and resolves the per-user token itself.
func (c *Client) CallTool(ctx context.Context, userID, appID, name string, args map[string]any) (*CallResult, error) {
	payload := map[string]any{"user_id": userID, "app_id": appID, "name": name, "args": args}
	accountFields(userID, payload)
	body, _ := json.Marshal(payload)
	st, data, err := c.do(ctx, http.MethodPost, "/rpc/tools/call", body, nil)
	if err != nil {
		return nil, err
	}
	if st != http.StatusOK && st != http.StatusBadRequest {
		return nil, fmt.Errorf("hub tools/call HTTP %d: %s", st, truncate(data))
	}
	var out CallResult
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UploadFile stages a workspace file's bytes at the Hub, returning a handle whose
// ID can be passed to a tool (e.g. drive.upload_file's file_id). Bytes never go
// through the LLM.
func (c *Client) UploadFile(ctx context.Context, userID, filename, mime string, r io.Reader) (*FileHandle, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if mime == "" {
		mime = "application/octet-stream"
	}
	st, data, err := c.do(ctx, http.MethodPost, "/files", raw, map[string]string{
		"Content-Type":       mime,
		"X-Runtime-User-Id":  userID,
		"X-Runtime-Filename": filename,
	})
	if err != nil {
		return nil, err
	}
	if st != http.StatusOK {
		return nil, fmt.Errorf("hub /files HTTP %d: %s", st, truncate(data))
	}
	var out struct {
		File FileHandle `json:"file"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out.File, nil
}

// DownloadFile streams a staged blob's bytes (Hub → caller), for materializing a
// returned file handle into the session workspace.
func (c *Client) DownloadFile(ctx context.Context, userID, fileID string, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/files/"+fileID, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Runtime-Service-Token", c.secret)
	req.Header.Set("X-Runtime-User-Id", userID)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("hub download HTTP %d: %s", resp.StatusCode, string(b))
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

func truncate(b []byte) string {
	s := string(b)
	if len(s) > 240 {
		return s[:240]
	}
	return s
}
