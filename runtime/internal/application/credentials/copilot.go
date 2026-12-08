package credentials

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

const (
	copilotProvider   = "github_copilot"
	copilotClientID   = "Iv1.b507a08c87ecfe98"
	ghDeviceCodeURL   = "https://github.com/login/device/code"
	ghTokenURL        = "https://github.com/login/oauth/access_token"
	ghCopilotTokenURL = "https://api.github.com/copilot_internal/v2/token"
	copilotAPIBase    = "https://api.githubcopilot.com"
)

func copilotEditorHeaders(req *http.Request) {
	req.Header.Set("Editor-Version", "vscode/1.96.0")
	req.Header.Set("Editor-Plugin-Version", "copilot-chat/0.27.0")
	req.Header.Set("User-Agent", "GithubCopilot/1.270.0")
	req.Header.Set("Accept", "application/json")
}

type DeviceFlow struct {
	State           string
	deviceCode      string
	UserCode        string
	VerificationURI string
	Interval        int
	ExpiresAt       time.Time
	Status          string
	CredentialID    string
	Err             string

	mu       sync.Mutex
	lastPoll time.Time
}

func (f *DeviceFlow) Public() map[string]any {
	var credID, errStr any
	if f.CredentialID != "" {
		credID = f.CredentialID
	}
	if f.Err != "" {
		errStr = f.Err
	}
	expiresIn := int(time.Until(f.ExpiresAt).Seconds())
	if expiresIn < 0 {
		expiresIn = 0
	}
	return map[string]any{
		"state":            f.State,
		"user_code":        f.UserCode,
		"verification_uri": f.VerificationURI,
		"expires_in":       expiresIn,
		"interval":         f.Interval,
		"status":           f.Status,
		"credential_id":    credID,
		"error":            errStr,
	}
}

type copilotFlows struct {
	mu    sync.Mutex
	flows map[string]*DeviceFlow
	httpc *http.Client
}

func newCopilotFlows() *copilotFlows {
	return &copilotFlows{
		flows: map[string]*DeviceFlow{},
		httpc: &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *copilotFlows) put(f *DeviceFlow) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for s, fl := range c.flows {
		if time.Since(fl.ExpiresAt) > time.Hour {
			delete(c.flows, s)
		}
	}
	c.flows[f.State] = f
}

func (c *copilotFlows) get(state string) *DeviceFlow {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flows[state]
}

func newState() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Store) CopilotStart(ctx context.Context) (*DeviceFlow, error) {
	body, _ := json.Marshal(map[string]string{"client_id": copilotClientID, "scope": "read:user"})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, ghDeviceCodeURL, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	copilotEditorHeaders(req)
	resp, err := s.copilot.httpc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach github device endpoint: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github device-flow refused (HTTP %d)", resp.StatusCode)
	}
	var d struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		Interval        int    `json:"interval"`
		ExpiresIn       int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &d); err != nil || d.DeviceCode == "" || d.UserCode == "" {
		return nil, fmt.Errorf("github device-flow returned no codes")
	}
	if d.VerificationURI == "" {
		d.VerificationURI = "https://github.com/login/device"
	}
	if d.Interval == 0 {
		d.Interval = 5
	}
	if d.ExpiresIn == 0 {
		d.ExpiresIn = 900
	}
	flow := &DeviceFlow{
		State:           newState(),
		deviceCode:      d.DeviceCode,
		UserCode:        d.UserCode,
		VerificationURI: d.VerificationURI,
		Interval:        d.Interval,
		ExpiresAt:       time.Now().Add(time.Duration(d.ExpiresIn) * time.Second),
		Status:          "pending",
	}
	s.copilot.put(flow)
	return flow, nil
}

func (s *Store) CopilotPoll(ctx context.Context, userID, state string) (*DeviceFlow, error) {
	flow := s.copilot.get(state)
	if flow == nil {
		return nil, ErrNotFound
	}
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if flow.Status != "pending" {
		return flow, nil
	}
	if time.Now().After(flow.ExpiresAt) {
		flow.Status = "expired"
		flow.Err = "Device code expired before authorization."
		return flow, nil
	}
	if !flow.lastPoll.IsZero() && time.Since(flow.lastPoll) < time.Duration(flow.Interval)*time.Second {
		return flow, nil
	}
	flow.lastPoll = time.Now()

	body, _ := json.Marshal(map[string]string{
		"client_id":   copilotClientID,
		"device_code": flow.deviceCode,
		"grant_type":  "urn:ietf:params:oauth:grant-type:device_code",
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, ghTokenURL, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	copilotEditorHeaders(req)
	resp, err := s.copilot.httpc.Do(req)
	if err != nil {
		return flow, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var d struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		Interval         int    `json:"interval"`
	}
	_ = json.Unmarshal(raw, &d)
	if d.Interval > flow.Interval {
		flow.Interval = d.Interval
	}

	if d.AccessToken != "" {
		view, cerr := s.Create(ctx, userID, CreateInput{
			ProviderName: copilotProvider,
			ProviderType: "device_code",
			Label:        "GitHub Copilot",
			Name:         copilotProvider,
			Fields:       map[string]string{"api_key": d.AccessToken},
		})
		if cerr != nil {
			flow.Status = "error"
			flow.Err = "Authorized, but saving the credential failed: " + cerr.Error()
			return flow, nil
		}
		flow.Status = "connected"
		flow.CredentialID = view.ID
		return flow, nil
	}

	switch d.Error {
	case "authorization_pending":
	case "slow_down":
		if flow.Interval < 10 {
			flow.Interval = 10
		}
	case "expired_token", "expired_token_request":
		flow.Status = "expired"
		flow.Err = "Device code expired before authorization."
	case "access_denied", "incorrect_device_code", "incorrect_client_credentials":
		flow.Status = "error"
		flow.Err = strings.TrimSpace(d.Error + ": " + d.ErrorDescription)
	}
	return flow, nil
}

type CopilotModel struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Vendor            string `json:"vendor"`
	Version           string `json:"version"`
	Preview           bool   `json:"preview"`
	ContextWindow     *int   `json:"context_window"`
	MaxOutputTokens   *int   `json:"max_output_tokens"`
	SupportsToolCalls bool   `json:"supports_tool_calls"`
	SupportsVision    bool   `json:"supports_vision"`
}

func (s *Store) CopilotModels(ctx context.Context, userID, credentialID string) (string, []CopilotModel, error) {
	id, fields, err := s.revealForProvider(ctx, userID, copilotProvider, credentialID)
	if err != nil {
		return "", nil, err
	}
	ghToken := fields["api_key"]
	if ghToken == "" {
		return "", nil, fmt.Errorf("credential has no api_key field")
	}
	copilotToken, err := s.exchangeCopilotToken(ctx, ghToken)
	if err != nil {
		return "", nil, err
	}
	models, err := s.fetchCopilotModels(ctx, copilotToken)
	if err != nil {
		return "", nil, err
	}
	return id, models, nil
}

func (s *Store) exchangeCopilotToken(ctx context.Context, ghToken string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ghCopilotTokenURL, nil)
	req.Header.Set("Authorization", "token "+ghToken)
	copilotEditorHeaders(req)
	resp, err := s.copilot.httpc.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach api.github.com: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return "", fmt.Errorf("github rejected the token (HTTP %d) — it may be revoked or lack Copilot access", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("copilot token exchange failed (HTTP %d)", resp.StatusCode)
	}
	var d struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &d); err != nil || d.Token == "" {
		return "", fmt.Errorf("copilot token endpoint returned no token")
	}
	return d.Token, nil
}

func (s *Store) fetchCopilotModels(ctx context.Context, copilotToken string) ([]CopilotModel, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, copilotAPIBase+"/models", nil)
	req.Header.Set("Authorization", "Bearer "+copilotToken)
	req.Header.Set("Copilot-Integration-Id", "vscode-chat")
	copilotEditorHeaders(req)
	resp, err := s.copilot.httpc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach api.githubcopilot.com: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("copilot models endpoint failed (HTTP %d)", resp.StatusCode)
	}
	var d struct {
		Data []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Vendor       string `json:"vendor"`
			Version      string `json:"version"`
			Preview      bool   `json:"preview"`
			Capabilities struct {
				Type   string `json:"type"`
				Limits struct {
					MaxContextWindowTokens *int `json:"max_context_window_tokens"`
					MaxOutputTokens        *int `json:"max_output_tokens"`
				} `json:"limits"`
				Supports struct {
					ToolCalls bool `json:"tool_calls"`
					Vision    bool `json:"vision"`
				} `json:"supports"`
			} `json:"capabilities"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("copilot models response unparseable")
	}
	out := make([]CopilotModel, 0, len(d.Data))
	for _, m := range d.Data {
		if m.ID == "" {
			continue
		}
		if t := m.Capabilities.Type; t != "" && t != "chat" {
			continue
		}
		out = append(out, CopilotModel{
			ID:                m.ID,
			Name:              orStr(m.Name, m.ID),
			Vendor:            m.Vendor,
			Version:           m.Version,
			Preview:           m.Preview,
			ContextWindow:     m.Capabilities.Limits.MaxContextWindowTokens,
			MaxOutputTokens:   m.Capabilities.Limits.MaxOutputTokens,
			SupportsToolCalls: m.Capabilities.Supports.ToolCalls,
			SupportsVision:    m.Capabilities.Supports.Vision,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Vendor != out[j].Vendor {
			return out[i].Vendor < out[j].Vendor
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *Store) revealForProvider(ctx context.Context, userID, provider, credentialID string) (string, map[string]string, error) {
	q := s.db.WithContext(ctx).Where("user_id = ? AND provider_name = ?", userID, provider)
	if credentialID != "" {
		q = q.Where("id = ?", credentialID)
	}
	var row models.UserCredential
	if err := q.Order("updated_at DESC").First(&row).Error; err != nil {
		return "", nil, ErrNotFound
	}
	plain, err := s.sealer.Open(row.Sealed)
	if err != nil {
		return "", nil, err
	}
	fields := map[string]string{}
	if len(plain) > 0 {
		_ = json.Unmarshal(plain, &fields)
	}
	return row.ID, fields, nil
}

func orStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
