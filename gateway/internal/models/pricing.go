package models

// PriceTier holds prices that apply to a whole request once its input,
// cached tokens included, passes AboveInputTokens. A price left at 0 keeps
// the model's own.
type PriceTier struct {
	AboveInputTokens    int     `json:"above_input_tokens"`
	CostPer1KInput      float64 `json:"cost_per_1k_input_tokens,omitempty"`
	CostPer1KOutput     float64 `json:"cost_per_1k_output_tokens,omitempty"`
	CostPer1KCacheRead  float64 `json:"cost_per_1k_cache_read_tokens,omitempty"`
	CostPer1KCacheWrite float64 `json:"cost_per_1k_cache_write_tokens,omitempty"`
}

// Usage is what one call consumed.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	CacheReadTokens  int
	CacheWriteTokens int
	AudioSeconds     float64
	WebSearches      int
	Images           int
}

// rates returns the per-1k prices for a request with that many input tokens.
func (m Model) rates(inputTokens int) (in, out, cacheRead, cacheWrite float64) {
	in, out, cacheRead, cacheWrite = m.CostPer1KInput, m.CostPer1KOutput, m.CostPer1KCacheRead, m.CostPer1KCacheWrite
	best := -1
	for i, t := range m.PriceTiers {
		if t.AboveInputTokens > 0 && inputTokens > t.AboveInputTokens && (best < 0 || t.AboveInputTokens > m.PriceTiers[best].AboveInputTokens) {
			best = i
		}
	}
	if best < 0 {
		return
	}
	t := m.PriceTiers[best]
	if t.CostPer1KInput > 0 {
		in = t.CostPer1KInput
	}
	if t.CostPer1KOutput > 0 {
		out = t.CostPer1KOutput
	}
	if t.CostPer1KCacheRead > 0 {
		cacheRead = t.CostPer1KCacheRead
	}
	if t.CostPer1KCacheWrite > 0 {
		cacheWrite = t.CostPer1KCacheWrite
	}
	return
}

// ListPrice prices a call with the model's price list, tiers and web
// searches included. The token multiplier weighs the tokens only; audio
// minutes and web searches are billed as priced.
func (m Model) ListPrice(u Usage) float64 {
	prompt := max(u.PromptTokens, 0)
	completion := max(u.CompletionTokens, 0)
	cacheRead := max(u.CacheReadTokens, 0)
	cacheWrite := max(u.CacheWriteTokens, 0)
	fresh := max(prompt-cacheRead-cacheWrite, 0)
	return m.price(int64(fresh), int64(completion), int64(cacheRead), int64(cacheWrite), u, max(prompt, fresh+cacheRead+cacheWrite))
}

func (m Model) TierInputs() []int {
	out := make([]int, 0, len(m.PriceTiers))
	for _, t := range m.PriceTiers {
		if t.AboveInputTokens > 0 {
			out = append(out, t.AboveInputTokens)
		}
	}
	return out
}

func (m Model) PriceTotals(fresh, completion, cacheRead, cacheWrite int64, audioSeconds float64, webSearches, images int64, inputTokens int) float64 {
	return m.price(max(fresh, 0), max(completion, 0), max(cacheRead, 0), max(cacheWrite, 0), Usage{AudioSeconds: audioSeconds, WebSearches: int(webSearches), Images: int(images)}, inputTokens)
}

func (m Model) price(fresh, completion, cacheRead, cacheWrite int64, u Usage, inputTokens int) float64 {
	mult := m.TokenMultiplier
	if mult <= 0 {
		mult = 1
	}
	in, out, cr, cw := m.rates(inputTokens)
	tokens := float64(fresh)*mult/1000*in +
		float64(completion)*mult/1000*out +
		float64(cacheRead)*mult/1000*cr +
		float64(cacheWrite)*mult/1000*cw
	return tokens +
		max(u.AudioSeconds, 0)/60*m.CostPerMinuteAudio +
		float64(max(u.WebSearches, 0))*m.CostPerWebSearch +
		float64(max(u.Images, 0))*m.CostPerImage
}
