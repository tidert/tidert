package ocr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Backend interface {
	OCR(ctx context.Context, mime string, data []byte) (string, error)
}

type Config struct {
	Backend   string
	Model     string
	Endpoint  string
	APIKey    string
	Languages []string
	MaxPages  int
	Timeout   time.Duration
	Headers   map[string]string
}

func New(cfg Config) (Backend, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Backend)) {
	case "none", "off", "disabled":
		return nil, nil
	case "", "auto":
		if !LocalAvailable() {
			return nil, nil
		}
		return localBackend{maxPages: cfg.MaxPages}, nil
	case "local":
		if !LocalAvailable() {
			return nil, errors.New("ocr: backend \"local\" needs pdftoppm and tesseract installed")
		}
		return localBackend{maxPages: cfg.MaxPages}, nil
	case "http":
		if strings.TrimSpace(cfg.Endpoint) == "" {
			return nil, errors.New("ocr: backend \"http\" requires workers.ocr.endpoint")
		}
		return newHTTP(cfg), nil
	default:
		return nil, fmt.Errorf("ocr: unknown backend %q (supported: auto, local, http, none)", cfg.Backend)
	}
}

type httpBackend struct {
	endpoint string
	model    string
	apiKey   string
	langs    []string
	headers  map[string]string
	client   *http.Client
}

func newHTTP(cfg Config) *httpBackend {
	to := cfg.Timeout
	if to <= 0 {
		to = 60 * time.Second
	}
	return &httpBackend{
		endpoint: cfg.Endpoint,
		model:    cfg.Model,
		apiKey:   cfg.APIKey,
		langs:    cfg.Languages,
		headers:  cfg.Headers,
		client:   &http.Client{Timeout: to},
	}
}

func (b *httpBackend) OCR(ctx context.Context, mime string, data []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mime)
	if b.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+b.apiKey)
	}
	if b.model != "" {
		req.Header.Set("X-OCR-Model", b.model)
	}
	if len(b.langs) > 0 {
		req.Header.Set("X-OCR-Languages", strings.Join(b.langs, ","))
	}
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ocr: http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return parseText(body), nil
}

func parseText(body []byte) string {
	if t := strings.TrimSpace(string(body)); strings.HasPrefix(t, "{") {
		var env struct {
			Text   string `json:"text"`
			Result string `json:"result"`
		}
		if json.Unmarshal(body, &env) == nil {
			if env.Text != "" {
				return env.Text
			}
			if env.Result != "" {
				return env.Result
			}
		}
	}
	return string(body)
}
