package pricecatalog

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/fluxrt/fluxrt/gateway/internal/models"
)

type Price struct {
	Input      float64            `json:"cost_per_1k_input_tokens"`
	Output     float64            `json:"cost_per_1k_output_tokens"`
	CacheRead  float64            `json:"cost_per_1k_cache_read_tokens"`
	CacheWrite float64            `json:"cost_per_1k_cache_write_tokens"`
	Tiers      []models.PriceTier `json:"price_tiers"`
	WebSearch  float64            `json:"cost_per_web_search"`
	MaxContext int                `json:"max_context_tokens"`
	Source     string             `json:"source"`
	Key        string             `json:"key"`
	Provider   string             `json:"provider"`
}

const (
	FormatLiteLLM    = "litellm"
	FormatOpenRouter = "openrouter"
)

func per1K(perToken float64) float64 {
	return math.Round(perToken*1000*1e12) / 1e12
}

func Parse(format, source string, data []byte) (map[string]Price, error) {
	switch format {
	case FormatLiteLLM:
		return parseLiteLLM(source, data)
	case FormatOpenRouter:
		return parseOpenRouter(source, data)
	}
	return nil, fmt.Errorf("pricecatalog: unknown format %q", format)
}

var litellmTier = regexp.MustCompile(`^(input_cost_per_token|output_cost_per_token|cache_read_input_token_cost|cache_creation_input_token_cost)_above_(\d+)k_tokens$`)

func parseLiteLLM(source string, data []byte) (map[string]Price, error) {
	var raw map[string]map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("pricecatalog: %s: %w", source, err)
	}
	out := make(map[string]Price, len(raw))
	for key, e := range raw {
		if key == "sample_spec" {
			continue
		}
		mode, _ := e["mode"].(string)
		if mode != "" && mode != "chat" && mode != "completion" && mode != "responses" && mode != "embedding" {
			continue
		}
		in, okIn := num(e["input_cost_per_token"])
		outp, okOut := num(e["output_cost_per_token"])
		if !okIn && !okOut {
			continue
		}
		provider, _ := e["litellm_provider"].(string)
		p := Price{Input: per1K(in), Output: per1K(outp), Source: source, Key: key, Provider: provider}
		if v, ok := num(e["cache_read_input_token_cost"]); ok {
			p.CacheRead = per1K(v)
		}
		if v, ok := num(e["cache_creation_input_token_cost"]); ok {
			p.CacheWrite = per1K(v)
		}
		if v, ok := num(e["max_input_tokens"]); ok {
			p.MaxContext = int(v)
		}
		if s, ok := e["search_context_cost_per_query"].(map[string]any); ok {
			if v, ok := num(s["search_context_size_medium"]); ok {
				p.WebSearch = v
			}
		}
		tiers := map[int]*models.PriceTier{}
		for field, v := range e {
			m := litellmTier.FindStringSubmatch(field)
			if m == nil {
				continue
			}
			f, ok := num(v)
			if !ok {
				continue
			}
			k, _ := strconv.Atoi(m[2])
			t := tiers[k]
			if t == nil {
				t = &models.PriceTier{AboveInputTokens: k * 1000}
				tiers[k] = t
			}
			switch m[1] {
			case "input_cost_per_token":
				t.CostPer1KInput = per1K(f)
			case "output_cost_per_token":
				t.CostPer1KOutput = per1K(f)
			case "cache_read_input_token_cost":
				t.CostPer1KCacheRead = per1K(f)
			case "cache_creation_input_token_cost":
				t.CostPer1KCacheWrite = per1K(f)
			}
		}
		p.Tiers = sortedTiers(tiers)
		out[strings.ToLower(key)] = p
	}
	return out, nil
}

func parseOpenRouter(source string, data []byte) (map[string]Price, error) {
	var raw struct {
		Data []struct {
			ID            string         `json:"id"`
			ContextLength int            `json:"context_length"`
			Pricing       map[string]any `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("pricecatalog: %s: %w", source, err)
	}
	out := make(map[string]Price, len(raw.Data))
	for _, m := range raw.Data {
		in, okIn := num(m.Pricing["prompt"])
		outp, okOut := num(m.Pricing["completion"])
		if !okIn || !okOut || in < 0 || outp < 0 {
			continue
		}
		p := Price{Input: per1K(in), Output: per1K(outp), MaxContext: m.ContextLength, Source: source, Key: m.ID, Provider: "openrouter"}
		if v, ok := num(m.Pricing["input_cache_read"]); ok {
			p.CacheRead = per1K(v)
		}
		if v, ok := num(m.Pricing["input_cache_write"]); ok {
			p.CacheWrite = per1K(v)
		}
		if v, ok := num(m.Pricing["web_search"]); ok {
			p.WebSearch = v
		}
		tiers := map[int]*models.PriceTier{}
		if overrides, ok := m.Pricing["overrides"].([]any); ok {
			for _, o := range overrides {
				ov, ok := o.(map[string]any)
				if !ok {
					continue
				}
				minPrompt, ok := num(ov["min_prompt_tokens"])
				if !ok || minPrompt <= 0 || len(ov) == 0 {
					continue
				}
				t := &models.PriceTier{AboveInputTokens: int(minPrompt)}
				if v, ok := num(ov["prompt"]); ok {
					t.CostPer1KInput = per1K(v)
				}
				if v, ok := num(ov["completion"]); ok {
					t.CostPer1KOutput = per1K(v)
				}
				if v, ok := num(ov["input_cache_read"]); ok {
					t.CostPer1KCacheRead = per1K(v)
				}
				if v, ok := num(ov["input_cache_write"]); ok {
					t.CostPer1KCacheWrite = per1K(v)
				}
				tiers[t.AboveInputTokens] = t
			}
		}
		p.Tiers = sortedTiers(tiers)
		out[strings.ToLower(m.ID)] = p
	}
	return out, nil
}

func sortedTiers(m map[int]*models.PriceTier) []models.PriceTier {
	if len(m) == 0 {
		return nil
	}
	out := make([]models.PriceTier, 0, len(m))
	for _, t := range m {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AboveInputTokens < out[j].AboveInputTokens })
	return out
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}
