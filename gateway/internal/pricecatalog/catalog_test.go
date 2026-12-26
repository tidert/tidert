package pricecatalog

import (
	"os"
	"testing"
)

func load(t *testing.T) []Catalog {
	t.Helper()
	var out []Catalog
	for _, c := range []struct{ name, format, file string }{
		{"litellm", FormatLiteLLM, "testdata/litellm.json"},
		{"openrouter", FormatOpenRouter, "testdata/openrouter.json"},
	} {
		data, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		e, err := Parse(c.format, c.name, data)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, Catalog{Name: c.name, Format: c.format, Entries: e})
	}
	return out
}

func TestCatalog_ReadsBothPublicFormats(t *testing.T) {
	cats := load(t)
	gpt := cats[0].Entries["gpt-4o"]
	if gpt.Input != 0.0025 || gpt.Output != 0.01 || gpt.CacheRead != 0.00125 || gpt.MaxContext != 128000 {
		t.Fatalf("litellm gpt-4o: %+v", gpt)
	}
	gem := cats[0].Entries["gemini/gemini-2.5-pro"]
	if len(gem.Tiers) != 1 || gem.Tiers[0].AboveInputTokens != 200000 || gem.Tiers[0].CostPer1KInput != 0.0025 || gem.Tiers[0].CostPer1KOutput != 0.015 || gem.WebSearch != 0.035 {
		t.Fatalf("litellm gemini tiers: %+v", gem)
	}
	son := cats[1].Entries["anthropic/claude-sonnet-4.5"]
	if son.Input != 0.003 || son.Output != 0.015 || son.CacheRead != 0.0003 || son.CacheWrite != 0.00375 || son.WebSearch != 0.01 {
		t.Fatalf("openrouter sonnet: %+v", son)
	}
	if len(son.Tiers) != 1 || son.Tiers[0].AboveInputTokens != 200000 || son.Tiers[0].CostPer1KInput != 0.006 || son.Tiers[0].CostPer1KOutput != 0.0225 {
		t.Fatalf("openrouter sonnet tiers: %+v", son.Tiers)
	}
}

func TestCatalog_FindsAModelHoweverItIsRouted(t *testing.T) {
	cats := load(t)
	for _, c := range []struct {
		name  string
		m     Model
		key   string
		input float64
	}{
		{"openai direct", Model{BaseURL: "https://api.openai.com/v1", Compat: "openai", RealModelID: "gpt-4o"}, "gpt-4o", 0.0025},
		{"anthropic direct", Model{ProviderSlug: "anthropic", Compat: "anthropic", RealModelID: "claude-sonnet-4-5"}, "claude-sonnet-4-5", 0.003},
		{"openrouter", Model{BaseURL: "https://openrouter.ai/api/v1", Compat: "openai", RealModelID: "anthropic/claude-sonnet-4.5"}, "anthropic/claude-sonnet-4.5", 0.003},
		{"vercel", Model{BaseURL: "https://ai-gateway.vercel.sh/v1", Compat: "openai", RealModelID: "anthropic/claude-sonnet-4"}, "vercel_ai_gateway/anthropic/claude-sonnet-4", 0.003},
		{"gemini", Model{BaseURL: "https://generativelanguage.googleapis.com/v1beta", Compat: "gemini", RealModelID: "gemini-2.5-pro"}, "", 0.00125},
	} {
		p, ok := Lookup(c.m, cats)
		if !ok || p.Input != c.input || (c.key != "" && p.Key != c.key) {
			t.Fatalf("%s: found=%v %+v", c.name, ok, p)
		}
	}
}

func TestCatalog_AnUnknownHostNeverTakesAPriceByNameAlone(t *testing.T) {
	cats := load(t)
	if p, ok := Lookup(Model{BaseURL: "https://llm.internal.example/v1", Compat: "openai", RealModelID: "gpt-4o"}, cats); ok {
		t.Fatalf("a self-hosted gpt-4o took the public price: %+v", p)
	}
}

func TestCatalog_AProviderNeverTakesAnotherProvidersPrice(t *testing.T) {
	cats := load(t)
	p, ok := Lookup(Model{ProviderSlug: "anthropic", Compat: "anthropic", RealModelID: "claude-sonnet-4-5"}, cats)
	if !ok || p.Provider != "anthropic" || len(p.Tiers) != 0 {
		t.Fatalf("direct Anthropic took OpenRouter's tiers: %+v", p)
	}
	if p, ok := Lookup(Model{BaseURL: "https://ai-gateway.vercel.sh/v1", Compat: "openai", RealModelID: "anthropic/claude-sonnet-4.5"}, cats); ok {
		t.Fatalf("a Vercel model missing from Vercel's prices took another seller's: %+v", p)
	}
	if p, ok := Lookup(Model{BaseURL: "https://openrouter.ai/api/v1", Compat: "openai", RealModelID: "gpt-4o"}, cats); ok {
		t.Fatalf("an OpenRouter model took OpenAI's direct price: %+v", p)
	}
	p, ok = Lookup(Model{BaseURL: "https://openrouter.ai/api/v1", Compat: "openai", RealModelID: "anthropic/claude-sonnet-4.5"}, cats)
	if !ok || p.Provider != "openrouter" || len(p.Tiers) != 1 {
		t.Fatalf("OpenRouter's own price with its tier: %+v", p)
	}
	g, ok := Lookup(Model{BaseURL: "https://generativelanguage.googleapis.com/v1beta", Compat: "gemini", RealModelID: "gemini-2.5-pro"}, cats)
	if !ok || g.Provider != "gemini" || g.Key != "gemini/gemini-2.5-pro" {
		t.Fatalf("the Gemini API took the Vertex entry: %+v", g)
	}
}

func TestCatalog_ChecksEachModelsPrices(t *testing.T) {
	cats := load(t)
	base := Model{BaseURL: "https://api.openai.com/v1", Compat: "openai", RealModelID: "gpt-4o", Kind: "chat"}
	right := base
	right.Input, right.Output, right.CacheRead = 0.0025, 0.01, 0.00125
	if c := Check(right, cats, 5); c.Status != StatusOK {
		t.Fatalf("right prices: %+v", c)
	}
	if c := Check(base, cats, 5); c.Status != StatusMissingPrice {
		t.Fatalf("no prices: %+v", c)
	}
	old := right
	old.Input, old.Output = 0.005, 0.015
	c := Check(old, cats, 5)
	if c.Status != StatusDiffers || len(c.Diffs) != 2 || c.Diffs[0].Catalog != 0.0025 {
		t.Fatalf("old prices: %+v", c)
	}
	close := right
	close.Input = 0.00251
	if c := Check(close, cats, 5); c.Status != StatusOK {
		t.Fatalf("within the drift: %+v", c)
	}
	sonnet := Model{ProviderSlug: "anthropic", Compat: "anthropic", RealModelID: "claude-sonnet-4-5", Kind: "chat",
		Input: 0.003, Output: 0.015, CacheRead: 0.0003, CacheWrite: 0.00375}
	if c := Check(sonnet, cats, 5); c.Status != StatusIncomplete || len(c.Diffs) != 1 || c.Diffs[0].Field != "cost_per_web_search" {
		t.Fatalf("no search price: %+v", c)
	}
	if c := Check(Model{Compat: "openai", BaseURL: "https://api.openai.com/v1", RealModelID: "my-finetune"}, cats, 5); c.Status != StatusNotFound {
		t.Fatalf("unknown: %+v", c)
	}
}

func TestCatalog_OffUnlessTheDeveloperTurnsItOn(t *testing.T) {
	for _, v := range []string{"", "off", "  "} {
		if s, err := ParseSources(v); err != nil || s != nil {
			t.Fatalf("%q: %v %v", v, s, err)
		}
	}
	if s, _ := ParseSources("on"); len(s) != 2 {
		t.Fatalf("on: %v", s)
	}
	if s, _ := ParseSources("openrouter"); len(s) != 1 || s[0].Format != FormatOpenRouter {
		t.Fatalf("openrouter: %v", s)
	}
	if s, _ := ParseSources("mine=litellm:https://prices.example.com/p.json"); len(s) != 1 || s[0].URL != "https://prices.example.com/p.json" {
		t.Fatalf("own mirror: %v", s)
	}
	if _, err := ParseSources("bogus"); err == nil {
		t.Fatal("bogus accepted")
	}
}

func TestCatalog_ProvidersOfTheCatalogueGetTheirOwnPrices(t *testing.T) {
	cats := load(t)
	for _, c := range []struct {
		name, base, model, key string
		input, cacheRead       float64
	}{
		{"together", "https://api.together.xyz/v1", "meta-llama/Llama-3.3-70B-Instruct-Turbo", "together_ai/meta-llama/Llama-3.3-70B-Instruct-Turbo", 0.00104, 0},
		{"fireworks", "https://api.fireworks.ai/inference/v1", "accounts/fireworks/models/deepseek-v3", "fireworks_ai/accounts/fireworks/models/deepseek-v3", 0.0009, 0},
		{"novita", "https://api.novita.ai/v3/openai", "deepseek/deepseek-v3.2", "novita/deepseek/deepseek-v3.2", 0.000269, 0.0001345},
		{"moonshot", "https://api.moonshot.ai/v1", "kimi-k2.5", "moonshot/kimi-k2.5", 0.0006, 0.0001},
		{"cohere", "https://api.cohere.ai", "command-a-03-2025", "command-a-03-2025", 0.0025, 0},
		{"cerebras", "https://api.cerebras.ai/v1", "llama-3.3-70b", "cerebras/llama-3.3-70b", 0.00085, 0},
	} {
		p, ok := Lookup(Model{BaseURL: c.base, Compat: "openai_compat", RealModelID: c.model}, cats)
		if !ok || p.Key != c.key || !samePrice(p.Input, c.input) || !samePrice(p.CacheRead, c.cacheRead) {
			t.Fatalf("%s: found=%v %+v", c.name, ok, p)
		}
	}
	if p, ok := Lookup(Model{BaseURL: "https://api.together.xyz/v1", Compat: "openai_compat", RealModelID: "deepseek/deepseek-v3.2"}, cats); ok {
		t.Fatalf("Together took Novita's price for a model it does not list: %+v", p)
	}
	if p, ok := Lookup(Model{BaseURL: "https://api.cerebras.ai/v1", Compat: "openai_compat", RealModelID: "kimi-k2.5"}, cats); ok {
		t.Fatalf("Cerebras took Moonshot's price by bare name: %+v", p)
	}
}
