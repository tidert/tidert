package tokencount

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	geminiDefaultBaseURL = "https://generativelanguage.googleapis.com"
	geminiAPIVersion     = "v1beta"
)

type GeminiCounter struct {
	HTTP *http.Client
}

func NewGeminiCounter(hc *http.Client) *GeminiCounter {
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &GeminiCounter{HTTP: hc}
}

type geminiCountRequest struct {
	Contents []geminiContent `json:"contents"`
}

type geminiContent struct {
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiCountResponse struct {
	TotalTokens int `json:"totalTokens"`
}

func (g *GeminiCounter) CountEach(ctx context.Context, texts []string, model string, apiKey, baseURL string) ([]int, error) {
	out := make([]int, len(texts))
	for i, t := range texts {
		if t == "" {
			continue
		}
		n, err := g.countOne(ctx, t, model, apiKey, baseURL)
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

func (g *GeminiCounter) countOne(ctx context.Context, text, model, apiKey, baseURL string) (int, error) {
	if apiKey == "" {
		return 0, fmt.Errorf("tokencount: gemini countTokens needs an api key")
	}
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = geminiDefaultBaseURL
	}
	body, err := json.Marshal(geminiCountRequest{
		Contents: []geminiContent{{Parts: []geminiPart{{Text: text}}}},
	})
	if err != nil {
		return 0, err
	}
	endpoint := fmt.Sprintf("%s/%s/models/%s:countTokens?key=%s",
		base, geminiAPIVersion, model, url.QueryEscape(apiKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("content-type", "application/json")
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("tokencount: gemini countTokens: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("tokencount: gemini countTokens: HTTP %d", resp.StatusCode)
	}
	var out geminiCountResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.TotalTokens, nil
}
