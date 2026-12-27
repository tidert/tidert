package app

import (
	"encoding/json"
	"math"
	"net/http"
	"testing"

	"github.com/tidert/tidert/gateway/internal/config"
)

type addModelsResult struct {
	Added []struct {
		Alias  string `json:"alias"`
		Routes int    `json:"routes"`
		Priced bool   `json:"priced"`
		Reason string `json:"reason"`
	} `json:"added"`
	Skipped []struct {
		Model  string `json:"model"`
		Reason string `json:"reason"`
	} `json:"skipped"`
}

func TestProviderModels_ChosenModelsAreAddedAndAnswerAtOnce(t *testing.T) {
	cat, _ := catalogServer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) {
		c.PriceCatalogs = "litellm=litellm:" + cat.URL + "/litellm.json,openrouter=openrouter:" + cat.URL + "/models"
	})
	g.route(up, "existing", "up-model")
	g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": "fake1openaicompat", "label": "second", "raw_value": "sk-fake-2"})
	up.reply = jsonReply("hello")

	code, out := g.do("POST", "/admin/providers/fake1openaicompat/models", map[string]any{"models": []string{"llama-x", "existing", "llama-x", " "}}, g.adminAuth...)
	var res addModelsResult
	if code != 200 || json.Unmarshal(out, &res) != nil {
		t.Fatalf("%d %s", code, out)
	}
	if len(res.Added) != 1 || res.Added[0].Alias != "llama-x" || res.Added[0].Routes != 2 || res.Added[0].Priced || res.Added[0].Reason == "" {
		t.Fatalf("added: %s", out)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("an existing name and an empty id must be skipped, said why: %s", out)
	}
	if code, out := g.do("POST", "/v1/chat/completions", map[string]any{"model": "llama-x", "messages": []any{map[string]any{"role": "user", "content": "hi"}}}); code != 200 {
		t.Fatalf("a just added model must answer: %d %s", code, out)
	}
	if up.last()["model"] != "llama-x" {
		t.Fatalf("the provider must get its own model id: %v", up.last()["model"])
	}

	if code, out := g.do("POST", "/admin/providers/nope/models", map[string]any{"models": []string{"a"}}, g.adminAuth...); code != http.StatusNotFound {
		t.Fatalf("unknown provider: %d %s", code, out)
	}
	g.admin("POST", "/admin/providers", map[string]any{"slug": "keyless", "name": "Keyless", "base_url": "https://keyless.test/v1", "compat": "openai_compat", "auth_type": "api_key"})
	if code, out := g.do("POST", "/admin/providers/keyless/models", map[string]any{"models": []string{"a"}}, g.adminAuth...); code != http.StatusBadRequest {
		t.Fatalf("a provider without a key: %d %s", code, out)
	}
}

func TestProviderModels_AModelInThePriceListsGetsItsPrice(t *testing.T) {
	cat, _ := catalogServer(t)
	g := newGateway(t, func(c *config.Config) {
		c.PriceCatalogs = "litellm=litellm:" + cat.URL + "/litellm.json,openrouter=openrouter:" + cat.URL + "/models"
	})
	g.admin("POST", "/admin/providers", map[string]any{"slug": "openai", "name": "OpenAI", "compat": "openai", "auth_type": "api_key"})
	g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": "openai", "label": "main", "raw_value": "sk-fake"})
	code, out := g.do("POST", "/admin/providers/openai/models", map[string]any{"models": []string{"gpt-4o"}}, g.adminAuth...)
	var res addModelsResult
	if code != 200 || json.Unmarshal(out, &res) != nil || len(res.Added) != 1 || !res.Added[0].Priced {
		t.Fatalf("%d %s", code, out)
	}
	m := g.admin("GET", "/admin/models/gpt-4o", nil)
	in, _ := m["cost_per_1k_input_tokens"].(float64)
	if math.Abs(in-0.0025) > 1e-9 {
		t.Fatalf("gpt-4o input price per 1k: %v", in)
	}
}

func TestWireCategory_AModelAddedToACategoryAnswers(t *testing.T) {
	up := newUpstream(t)
	g := newGateway(t, nil)
	g.route(up, "existing", "up-model")
	g.admin("POST", "/admin/credential-categories", map[string]any{"slug": "team", "name": "Team"})
	g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": "fake1openaicompat", "label": "team key", "raw_value": "sk-fake-3", "category": "team"})
	up.reply = jsonReply("hello")
	if code, out := g.do("POST", "/admin/models/wire-category", map[string]any{"category": "team", "provider_slug": "fake1openaicompat", "alias": "wired", "real_model_id": "up-wired"}, g.adminAuth...); code != 201 {
		t.Fatalf("wire: %d %s", code, out)
	}
	if code, out := g.do("POST", "/v1/chat/completions", map[string]any{"model": "wired", "messages": []any{map[string]any{"role": "user", "content": "hi"}}}); code != 200 || up.last()["model"] != "up-wired" {
		t.Fatalf("a wired model must answer through its provider: %d %s", code, out)
	}
}

func TestNativeLocalServers_AnswerThroughTheirOwnAddress(t *testing.T) {
	for _, slug := range []string{"ollama", "sgl"} {
		t.Run(slug, func(t *testing.T) {
			up := newUpstream(t)
			up.reply = jsonReply("hello")
			g := newGateway(t, nil)
			g.admin("POST", "/admin/providers", map[string]any{"slug": slug, "name": slug, "base_url": up.srv.URL + "/v1", "compat": "openai", "auth_type": "api_key"})
			g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": slug, "label": "local", "raw_value": "none"})
			code, out := g.do("POST", "/admin/providers/"+slug+"/models", map[string]any{"models": []string{"qwen-local"}}, g.adminAuth...)
			if code != 200 {
				t.Fatalf("%d %s", code, out)
			}
			if code, out := g.do("POST", "/v1/chat/completions", map[string]any{"model": "qwen-local", "messages": []any{map[string]any{"role": "user", "content": "hi"}}}); code != 200 {
				t.Fatalf("a local %s server must answer: %d %s", slug, code, out)
			}
		})
	}
}

func TestProviderModels_AModelOnThisMachineSaysNoProviderBillsIt(t *testing.T) {
	cat, _ := catalogServer(t)
	g := newGateway(t, func(c *config.Config) {
		c.PriceCatalogs = "litellm=litellm:" + cat.URL + "/litellm.json,openrouter=openrouter:" + cat.URL + "/models"
	})
	g.admin("POST", "/admin/providers", map[string]any{"slug": "ollama", "name": "Ollama", "base_url": "http://127.0.0.1:11434/v1", "compat": "openai_compat", "auth_type": "api_key"})
	g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": "ollama", "label": "local", "raw_value": "ollama"})
	g.admin("POST", "/admin/providers", map[string]any{"slug": "remote", "name": "Remote", "base_url": "https://remote.test/v1", "compat": "openai_compat", "auth_type": "api_key"})
	g.admin("POST", "/admin/credentials", map[string]any{"provider_slug": "remote", "label": "main", "raw_value": "sk-fake"})

	for slug, want := range map[string]struct {
		local  bool
		reason string
	}{"ollama": {true, "runs on this machine: no provider bills it"}, "remote": {false, "not in the price catalogs"}} {
		code, out := g.do("POST", "/admin/providers/"+slug+"/models", map[string]any{"models": []string{slug + "-model:7b"}}, g.adminAuth...)
		var res struct {
			Added []struct {
				Priced bool   `json:"priced"`
				Local  bool   `json:"local"`
				Reason string `json:"reason"`
			} `json:"added"`
		}
		if code != 200 || json.Unmarshal(out, &res) != nil || len(res.Added) != 1 {
			t.Fatalf("%s: %d %s", slug, code, out)
		}
		if a := res.Added[0]; a.Priced || a.Local != want.local || a.Reason != want.reason {
			t.Errorf("%s: %s, want local=%v reason %q", slug, out, want.local, want.reason)
		}
	}
	m := g.admin("GET", "/admin/models/ollama-model:7b", nil)
	if in, _ := m["cost_per_1k_input_tokens"].(float64); in != 0 {
		t.Fatalf("a model on this machine keeps the price it was given, 0: %v", in)
	}
}
