//go:build localtok

package tokencount

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nikolalohinski/gonja/v2"
	"github.com/nikolalohinski/gonja/v2/exec"
	"golang.org/x/sync/singleflight"
)

type chatTemplateCache struct {
	mu       sync.Mutex
	cache    map[string]string
	failures map[string]time.Time
	dir      string
	sf       singleflight.Group
	client   *http.Client
}

func newChatTemplateCache(dir string) *chatTemplateCache {
	return &chatTemplateCache{
		cache:    make(map[string]string),
		failures: make(map[string]time.Time),
		dir:      dir,
		client:   &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *chatTemplateCache) templateFor(hfRepo string) (string, bool) {
	c.mu.Lock()
	if t, ok := c.cache[hfRepo]; ok {
		c.mu.Unlock()
		return t, t != ""
	}
	if at, ok := c.failures[hfRepo]; ok && time.Since(at) < localHFFailureTTL {
		c.mu.Unlock()
		return "", false
	}
	c.mu.Unlock()

	v, _, _ := c.sf.Do(hfRepo, func() (any, error) {
		c.mu.Lock()
		if t, ok := c.cache[hfRepo]; ok {
			c.mu.Unlock()
			return t, nil
		}
		c.mu.Unlock()

		t := c.fetchAndCache(hfRepo)

		c.mu.Lock()
		c.cache[hfRepo] = t
		if t == "" {
			c.failures[hfRepo] = time.Now()
		}
		c.mu.Unlock()
		return t, nil
	})
	t, _ := v.(string)
	return t, t != ""
}

func (c *chatTemplateCache) fetchAndCache(hfRepo string) string {
	dest := filepath.Join(c.dir, filepath.FromSlash(hfRepo), "tokenizer_config.json")
	if data, err := os.ReadFile(dest); err == nil {
		return extractChatTemplate(data)
	}
	resp, err := c.client.Get("https://huggingface.co/" + hfRepo + "/resolve/main/tokenizer_config.json")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return ""
	}
	ct := extractChatTemplate(data)
	if ct == "" {
		return ""
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err == nil {
		_ = os.WriteFile(dest, data, 0o644)
	}
	return ct
}

func extractChatTemplate(data []byte) string {
	var cfg struct {
		ChatTemplate string `json:"chat_template"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return ""
	}
	return cfg.ChatTemplate
}

func renderChatTemplate(tmplStr string, messages []ChatMessage, toolSchemas []string) (string, error) {
	tmpl, err := gonja.FromString(tmplStr)
	if err != nil {
		return "", fmt.Errorf("tokencount: parse chat template: %w", err)
	}
	msgs := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		msgs = append(msgs, map[string]any{"role": m.Role, "content": m.Content})
	}
	tools := make([]any, 0, len(toolSchemas))
	for _, s := range toolSchemas {
		var t any
		if json.Unmarshal([]byte(s), &t) == nil {
			tools = append(tools, t)
		}
	}
	out, err := tmpl.ExecuteToString(exec.NewContext(map[string]any{
		"messages":              msgs,
		"tools":                 tools,
		"add_generation_prompt": true,
	}))
	if err != nil {
		return "", fmt.Errorf("tokencount: render chat template: %w", err)
	}
	return out, nil
}
