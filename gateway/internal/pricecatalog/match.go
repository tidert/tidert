package pricecatalog

import (
	"math"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/tidert/tidert/gateway/internal/models"
	"github.com/tidert/tidert/gateway/internal/providercatalog"
)

type Catalog struct {
	Name    string
	Format  string
	Entries map[string]Price
}

type Model struct {
	Alias         string             `json:"alias"`
	ProviderSlug  string             `json:"provider_slug"`
	RealModelID   string             `json:"real_model_id"`
	Kind          string             `json:"kind"`
	BaseURL       string             `json:"-"`
	Compat        string             `json:"-"`
	PricingSource string             `json:"pricing_source"`
	Input         float64            `json:"cost_per_1k_input_tokens"`
	Output        float64            `json:"cost_per_1k_output_tokens"`
	CacheRead     float64            `json:"cost_per_1k_cache_read_tokens"`
	CacheWrite    float64            `json:"cost_per_1k_cache_write_tokens"`
	WebSearch     float64            `json:"cost_per_web_search"`
	Tiers         []models.PriceTier `json:"price_tiers"`
	MaxContext    int                `json:"max_context_tokens"`
}

const (
	StatusOK           = "ok"
	StatusMissingPrice = "missing_price"
	StatusDiffers      = "differs"
	StatusIncomplete   = "incomplete"
	StatusNotFound     = "not_found"
)

type Diff struct {
	Field   string  `json:"field"`
	Current float64 `json:"current"`
	Catalog float64 `json:"catalog"`
}

type ModelCheck struct {
	Model   Model  `json:"model"`
	Status  string `json:"status"`
	Catalog *Price `json:"catalog,omitempty"`
	Diffs   []Diff `json:"diffs"`
}

var vendorHosts = []struct{ host, vendor string }{
	{"api.openai.com", "openai"},
	{"api.anthropic.com", "anthropic"},
	{"generativelanguage.googleapis.com", "gemini"},
	{"aiplatform.googleapis.com", "vertex"},
	{"api.mistral.ai", "mistral"},
	{"api.deepseek.com", "deepseek"},
	{"api.x.ai", "xai"},
	{"api.groq.com", "groq"},
}

var vendorNames = map[string]string{
	"openai": "openai", "anthropic": "anthropic", "gemini": "gemini", "google": "gemini", "vertex": "vertex",
	"mistral": "mistral", "mistralai": "mistral", "deepseek": "deepseek", "xai": "xai", "x-ai": "xai", "grok": "xai", "groq": "groq",
}

var litellmPrefix = map[string]string{
	"openai": "", "anthropic": "", "gemini": "gemini/", "vertex": "vertex_ai/", "mistral": "mistral/", "deepseek": "deepseek/", "xai": "xai/", "groq": "groq/",
}

var sellers = map[string][]string{
	"openai":     {"openai", "text-completion-openai"},
	"anthropic":  {"anthropic"},
	"gemini":     {"gemini"},
	"vertex":     {"vertex_ai-language-models", "vertex_ai"},
	"mistral":    {"mistral"},
	"deepseek":   {"deepseek"},
	"xai":        {"xai"},
	"groq":       {"groq"},
	"openrouter": {"openrouter"},
	"vercel":     {"vercel_ai_gateway"},
}

func seller(m Model) string {
	if r := router(m); r != "" {
		return r
	}
	host := strings.ToLower(m.BaseURL)
	for _, v := range vendorHosts {
		if strings.Contains(host, v.host) {
			return v.vendor
		}
	}
	if host != "" {
		if u, err := url.Parse(host); err == nil {
			if p, ok := providercatalog.ByHost(u.Hostname()); ok && p.Prices != "" {
				return p.Slug
			}
		}
		return ""
	}
	for _, s := range []string{strings.ToLower(m.Compat), strings.ToLower(m.ProviderSlug)} {
		if v, ok := vendorNames[s]; ok {
			return v
		}
	}
	if p, ok := providercatalog.Find(strings.ToLower(m.ProviderSlug)); ok && p.Prices != "" {
		return p.Slug
	}
	return ""
}

func sellerNames(who string) []string {
	if s, ok := sellers[who]; ok {
		return s
	}
	if p, ok := providercatalog.Find(who); ok && p.Prices != "" {
		return []string{p.Prices}
	}
	return nil
}

var (
	dashVersion = regexp.MustCompile(`(\d)-(\d)`)
	dotVersion  = regexp.MustCompile(`(\d)\.(\d)`)
)

func spellings(id string) []string {
	return uniq([]string{id, dashVersion.ReplaceAllString(id, "$1.$2"), dotVersion.ReplaceAllString(id, "$1-$2")})
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func router(m Model) string {
	host := strings.ToLower(m.BaseURL)
	switch {
	case strings.Contains(host, "openrouter.ai"):
		return "openrouter"
	case strings.Contains(host, "ai-gateway.vercel.sh"):
		return "vercel"
	}
	return ""
}

func keysFor(m Model, format string) []string {
	id := strings.ToLower(strings.TrimSpace(m.RealModelID))
	bare := id
	if i := strings.LastIndex(id, "/"); i >= 0 {
		bare = id[i+1:]
	}
	who := seller(m)
	var keys []string
	switch format {
	case FormatOpenRouter:
		if who == "openrouter" {
			keys = append(keys, spellings(id)...)
		}
	case FormatLiteLLM:
		switch who {
		case "openrouter":
			keys = append(keys, spellings("openrouter/"+id)...)
		case "vercel":
			keys = append(keys, spellings("vercel_ai_gateway/"+id)...)
		default:
			if p, ok := litellmPrefix[who]; ok {
				keys = append(keys, spellings(p+bare)...)
				keys = append(keys, spellings(bare)...)
			} else if names := sellerNames(who); len(names) > 0 {
				keys = append(keys, spellings(names[0]+"/"+id)...)
				keys = append(keys, spellings(names[0]+"/"+bare)...)
				keys = append(keys, spellings(id)...)
				keys = append(keys, spellings(bare)...)
			}
		}
	}
	return uniq(keys)
}

func Lookup(m Model, catalogs []Catalog) (Price, bool) {
	who := seller(m)
	allowed := map[string]bool{}
	for _, s := range sellerNames(who) {
		allowed[s] = true
	}
	if len(allowed) == 0 {
		return Price{}, false
	}
	var found []Price
	for _, c := range catalogs {
		for _, k := range keysFor(m, c.Format) {
			if p, ok := c.Entries[k]; ok && allowed[p.Provider] {
				found = append(found, p)
				break
			}
		}
	}
	if len(found) == 0 {
		return Price{}, false
	}
	best := found[0]
	for _, p := range found[1:] {
		if !samePrice(best.Input, p.Input) || !samePrice(best.Output, p.Output) {
			continue
		}
		if len(best.Tiers) == 0 && len(p.Tiers) > 0 {
			best.Tiers = p.Tiers
		}
		if best.WebSearch == 0 {
			best.WebSearch = p.WebSearch
		}
		if best.CacheRead == 0 {
			best.CacheRead = p.CacheRead
		}
		if best.CacheWrite == 0 {
			best.CacheWrite = p.CacheWrite
		}
		if best.MaxContext == 0 {
			best.MaxContext = p.MaxContext
		}
	}
	return best, true
}

func samePrice(a, b float64) bool {
	if a == b {
		return true
	}
	return math.Abs(a-b) <= 1e-9*math.Max(math.Abs(a), math.Abs(b))
}

func drifted(current, catalog, percent float64) bool {
	if catalog <= 0 {
		return false
	}
	return math.Abs(current-catalog)/catalog*100 > percent
}

func Check(m Model, catalogs []Catalog, driftPercent float64) ModelCheck {
	c := ModelCheck{Model: m, Status: StatusOK, Diffs: []Diff{}}
	p, ok := Lookup(m, catalogs)
	if !ok {
		c.Status = StatusNotFound
		return c
	}
	c.Catalog = &p
	base := []struct {
		field      string
		cur, cat   float64
		forEmbeds  bool
		missingKey bool
	}{
		{"cost_per_1k_input_tokens", m.Input, p.Input, true, true},
		{"cost_per_1k_output_tokens", m.Output, p.Output, false, true},
		{"cost_per_1k_cache_read_tokens", m.CacheRead, p.CacheRead, false, false},
		{"cost_per_1k_cache_write_tokens", m.CacheWrite, p.CacheWrite, false, false},
	}
	missing := false
	for _, b := range base {
		if m.Kind == "embedding" && !b.forEmbeds {
			continue
		}
		if drifted(b.cur, b.cat, driftPercent) {
			c.Diffs = append(c.Diffs, Diff{Field: b.field, Current: b.cur, Catalog: b.cat})
			if b.missingKey && b.cur == 0 {
				missing = true
			}
		}
	}
	switch {
	case missing:
		c.Status = StatusMissingPrice
	case len(c.Diffs) > 0:
		c.Status = StatusDiffers
	}
	if m.Kind != "embedding" {
		extra := false
		if p.WebSearch > 0 && drifted(m.WebSearch, p.WebSearch, driftPercent) {
			c.Diffs = append(c.Diffs, Diff{Field: "cost_per_web_search", Current: m.WebSearch, Catalog: p.WebSearch})
			extra = true
		}
		if len(p.Tiers) > 0 && !sameTiers(m.Tiers, p.Tiers, driftPercent) {
			c.Diffs = append(c.Diffs, Diff{Field: "price_tiers", Current: float64(len(m.Tiers)), Catalog: float64(len(p.Tiers))})
			extra = true
		}
		if extra && c.Status == StatusOK {
			c.Status = StatusIncomplete
		}
	}
	return c
}

func sameTiers(a, b []models.PriceTier, percent float64) bool {
	if len(a) != len(b) {
		return false
	}
	a = append([]models.PriceTier(nil), a...)
	b = append([]models.PriceTier(nil), b...)
	sort.Slice(a, func(i, j int) bool { return a[i].AboveInputTokens < a[j].AboveInputTokens })
	sort.Slice(b, func(i, j int) bool { return b[i].AboveInputTokens < b[j].AboveInputTokens })
	for i := range a {
		x, y := a[i], b[i]
		if x.AboveInputTokens != y.AboveInputTokens ||
			drifted(x.CostPer1KInput, y.CostPer1KInput, percent) || drifted(x.CostPer1KOutput, y.CostPer1KOutput, percent) ||
			drifted(x.CostPer1KCacheRead, y.CostPer1KCacheRead, percent) || drifted(x.CostPer1KCacheWrite, y.CostPer1KCacheWrite, percent) {
			return false
		}
	}
	return true
}
