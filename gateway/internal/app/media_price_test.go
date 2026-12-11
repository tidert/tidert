package app

import (
	"encoding/json"
	"testing"

	"github.com/tidert/tidert/gateway/internal/config"
)

func TestMedia_AnImageModelTakesItsPricePerImage(t *testing.T) {
	id := newIssuer(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/providers", map[string]any{"slug": "openai", "name": "OpenAI", "compat": "openai", "auth_type": "api_key"})
	code, out := g.do("POST", "/admin/models", map[string]any{"alias": "img", "provider_slug": "openai", "real_model_id": "gpt-image-1", "kind": "image", "cost_per_image": 0.042}, g.adminAuth...)
	if code != 201 {
		t.Fatalf("%d %s", code, out)
	}
	var m struct {
		PerImage float64 `json:"cost_per_image"`
	}
	_ = json.Unmarshal(out, &m)
	if m.PerImage != 0.042 {
		t.Fatalf("the price per image was not kept: %s", out)
	}
	if code, _ := g.do("PATCH", "/admin/models/img", map[string]any{"cost_per_image": 0.08}, g.adminAuth...); code != 200 {
		t.Fatalf("patch: %d", code)
	}
	if code, _ := g.do("PATCH", "/admin/models/img", map[string]any{"cost_per_image": -1}, g.adminAuth...); code != 400 {
		t.Fatalf("a negative image price was accepted: %d", code)
	}
}
