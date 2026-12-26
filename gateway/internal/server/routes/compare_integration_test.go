package routes

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
	"github.com/tidert/tidert/gateway/internal/models"
)

func TestCompare_RepricesEveryCallWithTheGatewaysOwnPrices(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	if _, err := pool.Exec(ctx, `INSERT INTO gateway_providers (slug, name, base_url, auth_type, compat) VALUES ('p', 'P', 'http://p', 'api_key', 'openai')`); err != nil {
		t.Fatal(err)
	}
	seed := func(alias string, in, out, cr, cw, mult float64, tiers string) {
		if _, err := pool.Exec(ctx, `
			INSERT INTO gateway_models (alias, provider_slug, real_model_id, cost_per_1k_input_tokens, cost_per_1k_output_tokens, cost_per_1k_cache_read_tokens, cost_per_1k_cache_write_tokens, token_multiplier, price_tiers)
			VALUES ($1, 'p', $8, $2, $3, $4, $5, $6, $7)`, alias, in, out, cr, cw, mult, tiers, alias); err != nil {
			t.Fatal(err)
		}
	}
	seed("src", 0.003, 0.015, 0.0003, 0.00375, 1, `[]`)
	seed("tiered", 0.00125, 0.01, 0.0003, 0, 1, `[{"above_input_tokens":200000,"cost_per_1k_input_tokens":0.0025,"cost_per_1k_output_tokens":0.015}]`)
	seed("marked-up", 0.0002, 0.0008, 0.00002, 0, 3, `[]`)
	seed("free", 0, 0, 0, 0, 1, `[]`)

	now := time.Now()
	calls := []db.UsageEvent{
		{PromptTokens: 1200, CompletionTokens: 300},
		{PromptTokens: 250000, CompletionTokens: 900, CacheReadTokens: 40000},
		{PromptTokens: 9000, CompletionTokens: 50, CacheReadTokens: 8000, CacheWriteTokens: 600},
		{PromptTokens: 100, CompletionTokens: 0, CacheReadTokens: 300},
		{PromptTokens: 210000, CompletionTokens: 10},
	}
	repo := db.NewUsageRepo(pool)
	billed := 0.0
	for i, c := range calls {
		c.UserID, c.Provider, c.Model, c.Kind, c.At = "u1", "p", "src", "chat", now.Add(-time.Duration(i+1)*time.Hour)
		c.TotalCostUSD = float64(i+1) * 0.01
		billed += c.TotalCostUSD
		if err := repo.Insert(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []db.UsageEvent{
		{UserID: "u1", Provider: "p", Model: "src", Kind: "chat", PromptTokens: 5000, CompletionTokens: 5000, CacheHit: true, At: now},
		{UserID: "u2", Provider: "p", Model: "src", Kind: "chat", PromptTokens: 777, CompletionTokens: 7, At: now},
		{UserID: "u1", Provider: "p", Model: "src", Kind: "chat", PromptTokens: 777, CompletionTokens: 7, At: now.Add(-10 * 24 * time.Hour)},
		{UserID: "u1", Provider: "p", Model: "tiered", Kind: "chat", PromptTokens: 10, CompletionTokens: 1, LatencyMS: 400, At: now},
		{UserID: "u1", Provider: "p", Model: "tiered", Kind: "chat", PromptTokens: 10, CompletionTokens: 1, LatencyMS: 600, At: now, ErrorClass: ptr("upstream")},
	} {
		if err := repo.Insert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}

	mrepo := models.NewRepo(pool, time.Millisecond)
	list, err := mrepo.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cat := map[string]models.Model{}
	for _, m := range list {
		cat[m.Alias] = m
	}
	want := func(alias string) float64 {
		sum := 0.0
		for _, c := range calls {
			sum += cat[alias].ListPrice(models.Usage{PromptTokens: c.PromptTokens, CompletionTokens: c.CompletionTokens, CacheReadTokens: c.CacheReadTokens, CacheWriteTokens: c.CacheWriteTokens})
		}
		return sum
	}

	h := &AdminHandler{DB: pool, Models: mrepo, MaxDays: 365}
	req := httptest.NewRequest("GET", "/admin/usage/compare-aliases?source=src&candidates=tiered,marked-up,free,missing,src&days=7&user_id=u1", nil)
	rec := httptest.NewRecorder()
	h.UsageCompareAliases(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var res compareResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Volume.Requests != 6 || res.Volume.CacheHits != 1 || res.Volume.LargeRequests != 2 || math.Abs(res.ActualCostUSD-billed) > 1e-9 {
		t.Fatalf("volume = %+v actual %v want %v", res.Volume, res.ActualCostUSD, billed)
	}
	byAlias := map[string]compareRow{}
	for _, c := range res.Candidates {
		byAlias[c.Alias] = c
	}
	if len(res.Candidates) != 5 || !res.Candidates[0].Source || res.Candidates[0].Alias != "src" {
		t.Fatalf("rows = %+v", res.Candidates)
	}
	for _, a := range []string{"src", "tiered", "marked-up"} {
		got := byAlias[a]
		if got.CostUSD == nil || math.Abs(*got.CostUSD-want(a)) > 2e-6 {
			t.Fatalf("%s costs %v, the gateway would bill %v", a, got.CostUSD, want(a))
		}
	}
	if res.SourceListUSD == nil || math.Abs(*res.SourceListUSD-want("src")) > 2e-6 {
		t.Fatalf("source list price = %v, want %v", res.SourceListUSD, want("src"))
	}
	if d := byAlias["tiered"].DeltaUSD; d == nil || math.Abs(*d-(want("tiered")-want("src"))) > 4e-6 {
		t.Fatalf("delta = %v", d)
	}
	if !byAlias["tiered"].Tiered || byAlias["marked-up"].Multiplier != 3 {
		t.Fatalf("tiered %+v marked-up %+v", byAlias["tiered"], byAlias["marked-up"])
	}
	if f := byAlias["free"]; !f.Found || f.Priced || f.CostUSD != nil {
		t.Fatalf("an alias with no price must not look free: %+v", f)
	}
	if m := byAlias["missing"]; m.Found || m.CostUSD != nil {
		t.Fatalf("missing = %+v", m)
	}
	o := byAlias["tiered"].Observed
	if o == nil || o.Requests != 2 || o.AvgLatencyMS == nil || *o.AvgLatencyMS != 500 || o.ErrorRate == nil || *o.ErrorRate != 0.5 {
		t.Fatalf("observed = %+v", o)
	}
}

func ptr(s string) *string { return &s }

func TestCompare_ShowsHowFastAndReliableEachProviderWas(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	repo := db.NewUsageRepo(pool)
	now := time.Now().UTC()
	ms := func(v int64) int64 { return v * int64(time.Millisecond) }
	for _, e := range []db.UsageEvent{
		{Provider: "a", ServedBy: "a", LatencyMS: 100, LatencyNS: ms(100), FirstTokenNS: ms(50), CompletionTokens: 100},
		{Provider: "a", ServedBy: "a", LatencyMS: 200, LatencyNS: ms(200), FirstTokenNS: ms(60), CompletionTokens: 100},
		{Provider: "a", ServedBy: "a", LatencyMS: 300, LatencyNS: ms(300), FirstTokenNS: ms(70), CompletionTokens: 100},
		{Provider: "a", ServedBy: "a", LatencyMS: 9000, LatencyNS: ms(9000), ErrorClass: ptr("upstream")},
		{Provider: "a", ServedBy: "b", LatencyMS: 1000, LatencyNS: ms(1000), CompletionTokens: 10},
		{Provider: "a", ServedBy: "a", LatencyMS: 1, LatencyNS: ms(1), CacheHit: true},
		{Provider: "c", ServedBy: "c", Model: "other", LatencyMS: 50, LatencyNS: ms(50)},
	} {
		if e.Model == "" {
			e.Model = "m"
		}
		e.UserID, e.Kind, e.At = "u1", "chat", now.Add(-time.Hour)
		if err := repo.Insert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	h := &AdminHandler{DB: pool, MaxDays: 365}
	rec := httptest.NewRecorder()
	h.UsageCompareAliases(rec, httptest.NewRequest("GET", "/admin/usage/compare-aliases?source=m&candidates=nothing&days=7", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var res compareResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	by := map[string]compareProvider{}
	for _, p := range res.Providers {
		if p.Model != "m" {
			t.Fatalf("a model that was not compared is listed: %+v", p)
		}
		by[p.Provider] = p
	}
	a, b := by["a"], by["b"]
	eq := func(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 0.01 }
	if a.Requests != 4 || a.Errors != 1 || a.ErrorRate != 0.25 || a.Share != 0.8 || a.HandedOff != 1 {
		t.Fatalf("a = %+v", a)
	}
	if !eq(a.P50MS, 200) || !eq(a.P95MS, 290) {
		t.Fatalf("a latency p50 %v p95 %v: a failed call must not count as fast or slow", a.P50MS, a.P95MS)
	}
	if a.FirstTokenCalls != 3 || !eq(a.FirstTokenP50MS, 60) || !eq(a.OutputTokPerSec, 300/0.42) {
		t.Fatalf("a first token %d %v, output %v", a.FirstTokenCalls, a.FirstTokenP50MS, a.OutputTokPerSec)
	}
	if b.Requests != 1 || b.HandedOff != 0 || !eq(b.P50MS, 1000) || b.FirstTokenP50MS != nil || b.OutputTokPerSec != nil {
		t.Fatalf("b = %+v", b)
	}
	if len(res.Providers) != 2 || res.Providers[0].Provider != "a" {
		t.Fatalf("order = %+v", res.Providers)
	}
}
