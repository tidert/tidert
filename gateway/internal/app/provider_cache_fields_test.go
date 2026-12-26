package app

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tidert/tidert/gateway/internal/config"
)

func cacheUsageReply(usage map[string]any) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "chatcmpl-c1", "object": "chat.completion", "created": 1730000000, "model": "up-model",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}},
			"usage":   usage})
	}
}

func TestProviderCache_EachProviderIsReadInTheFieldsItsDocsName(t *testing.T) {
	for _, c := range []struct {
		slug        string
		usage       map[string]any
		read, write int64
	}{
		{"qwen", map[string]any{"prompt_tokens": 3000, "completion_tokens": 5, "prompt_tokens_details": map[string]any{"cached_tokens": 2048, "cache_creation_input_tokens": 900}}, 2048, 900},
		{"venice", map[string]any{"prompt_tokens": 3000, "completion_tokens": 5, "prompt_tokens_details": map[string]any{"cached_tokens": 1024, "cache_creation_input_tokens": 1800}}, 1024, 1800},
		{"stepfun", map[string]any{"prompt_tokens": 3000, "completion_tokens": 5, "cached_tokens": 1500}, 1500, 0},
		{"together_ai", map[string]any{"prompt_tokens": 3000, "completion_tokens": 5, "cached_tokens": 2500}, 2500, 0},
		{"novita", map[string]any{"prompt_tokens": 3000, "completion_tokens": 5, "prompt_tokens_details": map[string]any{"cache_read_Prompt_tokens": 700, "cache_creation_Prompt_tokens": 300}}, 700, 300},
		{"nscale", map[string]any{"prompt_tokens": 3000, "completion_tokens": 5, "prompt_tokens_details": map[string]any{"cached_tokens": 600, "created_cache_tokens": 400}}, 600, 400},
		{"moonshot", map[string]any{"prompt_tokens": 3000, "completion_tokens": 5, "prompt_tokens_details": map[string]any{"cached_tokens": 1200, "cache_write_tokens": 300}}, 1200, 300},
	} {
		t.Run(c.slug, func(t *testing.T) {
			id := newIssuer(t)
			up := newUpstream(t)
			up.reply = cacheUsageReply(c.usage)
			g := newGateway(t, func(cfg *config.Config) { id.trust(cfg) })
			g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
			g.admin("POST", "/admin/providers", map[string]any{"slug": c.slug, "name": c.slug, "base_url": up.srv.URL + "/v1", "compat": "openai_compat", "auth_type": "api_key"})
			g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": c.slug, "label": "k", "raw_value": "sk-fake"})
			g.do("POST", "/admin/providers/"+c.slug+"/models", map[string]any{"models": []string{"m-" + c.slug}}, g.adminAuth...)
			user := "u-" + c.slug
			if code, out := g.do("POST", "/v1/chat/completions", map[string]any{"model": "m-" + c.slug, "messages": []any{map[string]any{"role": "user", "content": "hi"}}}, bearer(id.token(t, user))...); code != 200 {
				t.Fatalf("%d %s", code, out)
			}
			var read, write int64
			eventually(t, "the usage row", func() bool {
				return g.pool.QueryRow(context.Background(), `SELECT cache_read_tokens, cache_write_tokens FROM gateway_usage_events WHERE user_id = $1`, user).Scan(&read, &write) == nil
			})
			if read != c.read || write != c.write {
				t.Fatalf("cache read %d write %d, want %d %d", read, write, c.read, c.write)
			}
		})
	}
}
