package tokencount

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

const ollamaHFRepoPrefix = "https://huggingface.co/"

type OllamaResolver struct {
	mu    sync.Mutex
	cache map[string]string
	http  *http.Client
}

func NewOllamaResolver(hc *http.Client) *OllamaResolver {
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	return &OllamaResolver{cache: make(map[string]string), http: hc}
}

func (r *OllamaResolver) ResolveHFRepo(ctx context.Context, baseURL, model string) (string, bool) {
	key := baseURL + "|" + model
	r.mu.Lock()
	if v, ok := r.cache[key]; ok {
		r.mu.Unlock()
		return v, v != ""
	}
	r.mu.Unlock()

	repo := r.fetch(ctx, baseURL, model)

	r.mu.Lock()
	r.cache[key] = repo
	r.mu.Unlock()
	return repo, repo != ""
}

func (r *OllamaResolver) fetch(ctx context.Context, baseURL, model string) string {
	body, err := json.Marshal(map[string]string{"model": model})
	if err != nil {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(baseURL, "/")+"/api/show", strings.NewReader(string(body)))
	if err != nil {
		return ""
	}
	req.Header.Set("content-type", "application/json")
	resp, err := r.http.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var out struct {
		ModelInfo map[string]any `json:"model_info"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return ""
	}
	raw, _ := out.ModelInfo["general.base_model.0.repo_url"].(string)
	if !strings.HasPrefix(raw, ollamaHFRepoPrefix) {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(raw, ollamaHFRepoPrefix), "/")
}
