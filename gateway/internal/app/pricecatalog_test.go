package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/config"
)

func catalogServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	files := map[string]string{"/litellm.json": "../pricecatalog/testdata/litellm.json", "/models": "../pricecatalog/testdata/openrouter.json"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		f, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

type checkReport struct {
	Counts  map[string]int `json:"counts"`
	Sources []struct {
		Name   string `json:"name"`
		OK     bool   `json:"ok"`
		Models int    `json:"models"`
	} `json:"sources"`
	Models []struct {
		Model struct {
			Alias string `json:"alias"`
		} `json:"model"`
		Status string `json:"status"`
		Diffs  []struct {
			Field   string  `json:"field"`
			Current float64 `json:"current"`
			Catalog float64 `json:"catalog"`
		} `json:"diffs"`
	} `json:"models"`
}

func TestPrices_TheCatalogsFlagWrongPricesAndImportFixesThem(t *testing.T) {
	cat, hits := catalogServer(t)
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) {
		id.trust(c)
		c.PriceCatalogs = "litellm=litellm:" + cat.URL + "/litellm.json,openrouter=openrouter:" + cat.URL + "/models"
	})
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/providers", map[string]any{"slug": "anthropic", "name": "Anthropic", "compat": "anthropic", "auth_type": "api_key"})
	g.admin("POST", "/admin/providers", map[string]any{"slug": "openrouter", "name": "OpenRouter", "base_url": "https://openrouter.ai/api/v1", "compat": "openai", "auth_type": "api_key"})
	g.admin("POST", "/admin/models", map[string]any{"alias": "sonnet", "provider_slug": "anthropic", "real_model_id": "claude-sonnet-4-5",
		"cost_per_1k_input_tokens": 0.003, "cost_per_1k_output_tokens": 0.015, "cost_per_1k_cache_read_tokens": 0.0003, "cost_per_1k_cache_write_tokens": 0.00375})
	g.admin("POST", "/admin/models", map[string]any{"alias": "haiku-or", "provider_slug": "openrouter", "real_model_id": "anthropic/claude-haiku-4.5"})
	g.admin("POST", "/admin/models", map[string]any{"alias": "own", "provider_slug": "openrouter", "real_model_id": "acme/finetune-7b",
		"cost_per_1k_input_tokens": 0.001, "cost_per_1k_output_tokens": 0.002})
	_ = up

	_, out := g.do("GET", "/admin/pricing/alerts", nil, g.adminAuth...)
	var before struct {
		Enabled bool              `json:"enabled"`
		Alerts  []json.RawMessage `json:"alerts"`
	}
	_ = json.Unmarshal(out, &before)
	if !before.Enabled || len(before.Alerts) != 0 {
		t.Fatalf("alerts before any check: %s", out)
	}

	code, out := g.do("GET", "/admin/pricing/check", nil, g.adminAuth...)
	var rep checkReport
	_ = json.Unmarshal(out, &rep)
	if code != 200 || len(rep.Sources) != 2 || !rep.Sources[0].OK || !rep.Sources[1].OK {
		t.Fatalf("%d %s", code, out)
	}
	status := map[string]string{}
	for _, m := range rep.Models {
		status[m.Model.Alias] = m.Status
	}
	if status["sonnet"] != "incomplete" || status["haiku-or"] != "missing_price" || status["own"] != "not_found" {
		t.Fatalf("statuses %v: %s", status, out)
	}
	fetched := hits.Load()
	g.do("GET", "/admin/pricing/check", nil, g.adminAuth...)
	if hits.Load() != fetched {
		t.Fatal("a second check fetched the catalogs again instead of using the copy from the last hour")
	}

	_, out = g.do("GET", "/admin/pricing/alerts", nil, g.adminAuth...)
	var alerts struct {
		Alerts []struct {
			Model struct {
				Alias string `json:"alias"`
			} `json:"model"`
		} `json:"alerts"`
	}
	_ = json.Unmarshal(out, &alerts)
	if len(alerts.Alerts) != 1 || alerts.Alerts[0].Model.Alias != "haiku-or" {
		t.Fatalf("alerts: %s", out)
	}

	code, out = g.do("POST", "/admin/pricing/import", map[string]any{"aliases": []string{"haiku-or", "sonnet", "own", "ghost"}}, g.adminAuth...)
	var imp struct {
		Imported []struct {
			Alias string `json:"alias"`
		} `json:"imported"`
		Skipped []struct {
			Alias  string `json:"alias"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	_ = json.Unmarshal(out, &imp)
	if code != 200 || len(imp.Imported) != 2 || len(imp.Skipped) != 2 {
		t.Fatalf("%d %s", code, out)
	}

	_, out = g.do("GET", "/admin/models", nil, g.adminAuth...)
	var list struct {
		Rows []struct {
			Alias     string           `json:"alias"`
			Input     float64          `json:"cost_per_1k_input_tokens"`
			Output    float64          `json:"cost_per_1k_output_tokens"`
			Tiers     []map[string]any `json:"price_tiers"`
			WebSearch float64          `json:"cost_per_web_search"`
			Context   int              `json:"max_context_tokens"`
		} `json:"rows"`
	}
	_ = json.Unmarshal(out, &list)
	got := map[string]int{}
	for i, r := range list.Rows {
		got[r.Alias] = i
	}
	haiku, sonnet := list.Rows[got["haiku-or"]], list.Rows[got["sonnet"]]
	if haiku.Input != 0.001 || haiku.Output != 0.005 || haiku.Context == 0 {
		t.Fatalf("haiku after import: %+v", haiku)
	}
	if len(sonnet.Tiers) != 0 || sonnet.WebSearch != 0.01 || sonnet.Input != 0.003 {
		t.Fatalf("sonnet after import: %+v", sonnet)
	}

	_, out = g.do("GET", "/admin/pricing/check", nil, g.adminAuth...)
	rep = checkReport{}
	_ = json.Unmarshal(out, &rep)
	if rep.Counts["ok"] != 2 || rep.Counts["not_found"] != 1 {
		t.Fatalf("after import: %v", rep.Counts)
	}
}

func TestPrices_ByDefaultTheGatewayFetchesNothing(t *testing.T) {
	id := newIssuer(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	if code, _ := g.do("GET", "/admin/pricing/check", nil, g.adminAuth...); code != http.StatusServiceUnavailable {
		t.Fatalf("check with catalogs off: %d", code)
	}
	_, out := g.do("GET", "/admin/pricing/alerts", nil, g.adminAuth...)
	var a struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.Unmarshal(out, &a)
	if a.Enabled {
		t.Fatalf("%s", out)
	}
	if code, _ := g.do("GET", "/admin/pricing/check", nil, bearer(id.token(t, "user-1"))...); code != http.StatusForbidden && code != http.StatusUnauthorized {
		t.Fatalf("a user ran the price check: %d", code)
	}
}
