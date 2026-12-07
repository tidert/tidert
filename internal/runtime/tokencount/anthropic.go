package tokencount

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	anthropicDefaultBaseURL   = "https://api.anthropic.com"
	anthropicCountTokensPath  = "/v1/messages/count_tokens"
	anthropicAPIVersionHeader = "2023-06-01"
)

type AnthropicCounter struct {
	HTTP *http.Client
}

func NewAnthropicCounter(hc *http.Client) *AnthropicCounter {
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &AnthropicCounter{HTTP: hc}
}

type anthropicCountRequest struct {
	Model    string             `json:"model"`
	Messages []anthropicMessage `json:"messages"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicCountResponse struct {
	InputTokens int `json:"input_tokens"`
}

func (a *AnthropicCounter) CountEach(ctx context.Context, texts []string, model string, apiKey, baseURL string) ([]int, error) {
	out := make([]int, len(texts))
	for i, t := range texts {
		if t == "" {
			continue
		}
		n, err := a.countOne(ctx, t, model, apiKey, baseURL)
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

func (a *AnthropicCounter) countOne(ctx context.Context, text, model, apiKey, baseURL string) (int, error) {
	if apiKey == "" {
		return 0, fmt.Errorf("tokencount: anthropic count_tokens needs an api key")
	}
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = anthropicDefaultBaseURL
	}
	body, err := json.Marshal(anthropicCountRequest{
		Model:    model,
		Messages: []anthropicMessage{{Role: "user", Content: text}},
	})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+anthropicCountTokensPath, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", anthropicAPIVersionHeader)
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("tokencount: anthropic count_tokens: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("tokencount: anthropic count_tokens: HTTP %d", resp.StatusCode)
	}
	var out anthropicCountResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.InputTokens, nil
}
