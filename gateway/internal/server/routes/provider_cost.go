package routes

import (
	"encoding/json"
	"strconv"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/fluxrt/fluxrt/gateway/internal/account"
)

// reportedCost is what the provider says this call cost, 0 when it says
// nothing: usage.cost (OpenRouter, Perplexity, xAI and any OpenAI-compatible
// provider that sends it). What Vercel AI Gateway debited
// (provider_metadata.gateway.gatewayCost: inference plus surcharges, falling
// back to cost) wins over usage.cost, which Vercel fills with the inference
// cost alone.
func reportedCost(usage *schemas.BifrostLLMUsage, extra schemas.BifrostResponseExtraFields) float64 {
	if debited := inlineGatewayCost(rawResponseBytes(extra.RawResponse)); debited > 0 {
		return debited
	}
	if usage != nil && usage.Cost != nil && usage.Cost.TotalCost > 0 {
		return usage.Cost.TotalCost
	}
	return 0
}

type inlineCostChoice struct {
	Message *inlineCostHolder `json:"message"`
	Delta   *inlineCostHolder `json:"delta"`
}

type inlineCostHolder struct {
	ProviderMetadata struct {
		Anthropic struct {
			Usage struct {
				CacheCreation int `json:"cache_creation_input_tokens"`
				CacheRead     int `json:"cache_read_input_tokens"`
			} `json:"usage"`
		} `json:"anthropic"`
		Gateway struct {
			Cost        json.RawMessage `json:"cost"`
			GatewayCost json.RawMessage `json:"gatewayCost"`
		} `json:"gateway"`
	} `json:"provider_metadata"`
}

func inlineGatewayCost(raw []byte) float64 {
	if len(raw) == 0 {
		return 0
	}
	var body struct {
		Choices []inlineCostChoice `json:"choices"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return 0
	}
	total := 0.0
	for _, ch := range body.Choices {
		for _, h := range []*inlineCostHolder{ch.Message, ch.Delta} {
			if h == nil {
				continue
			}
			if debited := costValue(h.ProviderMetadata.Gateway.GatewayCost); debited > 0 {
				total += debited
			} else {
				total += costValue(h.ProviderMetadata.Gateway.Cost)
			}
		}
	}
	return total
}

func costValue(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return 0
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	var f float64
	_ = json.Unmarshal(raw, &f)
	return f
}

// needsRawResponse reports whether the provider's raw response must come
// back with the answer: for its cache counters or for its cost.
func needsRawResponse(providerSlug string) bool {
	return needsRawResponseCapture(providerSlug) || account.Default().InlineCost(providerSlug)
}

// inlineCacheTokens reads the cache counters an OpenAI-shaped answer leaves
// out but Vercel AI Gateway passes along from Anthropic
// (provider_metadata.anthropic.usage): cache writes in particular.
func inlineCacheTokens(raw []byte) (read, write int) {
	if len(raw) == 0 {
		return 0, 0
	}
	var body struct {
		Choices []inlineCostChoice `json:"choices"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return 0, 0
	}
	for _, ch := range body.Choices {
		for _, h := range []*inlineCostHolder{ch.Message, ch.Delta} {
			if h != nil {
				u := h.ProviderMetadata.Anthropic.Usage
				read, write = max(read, u.CacheRead), max(write, u.CacheCreation)
			}
		}
	}
	return read, write
}
