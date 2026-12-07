package app

import (
	"encoding/json"
	"math"
	"net/http"
	"testing"

	"github.com/fluxrt/fluxrt/gateway/internal/config"
)

func usageReply(usage map[string]any) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "chatcmpl-1", "object": "chat.completion", "created": 1, "model": "x",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "hi"}, "finish_reason": "stop"}},
			"usage":   usage})
	}
}

func TestBilling_LongPromptsAndWebSearchesAreBilledAsPublished(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.routePriced(up, "sonnet", "claude-sonnet-4-5", "openai_compat", price{input: 3, output: 15, cacheRead: 0.3, cacheWrite: 3.75})
	if code, out := g.do("PATCH", "/admin/models/sonnet", map[string]any{
		"price_tiers": []any{map[string]any{"above_input_tokens": 200000,
			"cost_per_1k_input_tokens": 0.006, "cost_per_1k_output_tokens": 0.0225}},
		"cost_per_web_search": 0.01,
	}, g.adminAuth...); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	_, out := g.do("GET", "/admin/models", nil, g.adminAuth...)
	var list struct {
		Rows []struct {
			Tiers     []map[string]any `json:"price_tiers"`
			WebSearch float64          `json:"cost_per_web_search"`
		} `json:"rows"`
	}
	_ = json.Unmarshal(out, &list)
	if len(list.Rows) != 1 || len(list.Rows[0].Tiers) != 1 || list.Rows[0].WebSearch != 0.01 {
		t.Fatalf("the model list does not show the tiers and the search price: %s", out)
	}

	calls := []struct {
		usage map[string]any
		want  float64
	}{
		{map[string]any{"prompt_tokens": 100000, "completion_tokens": 1000, "total_tokens": 101000}, 100*0.003 + 0.015},
		{map[string]any{"prompt_tokens": 250000, "completion_tokens": 1000, "total_tokens": 251000}, 250*0.006 + 0.0225},
		{map[string]any{"prompt_tokens": 1000, "completion_tokens": 100, "total_tokens": 1100,
			"completion_tokens_details": map[string]any{"num_search_queries": 3}}, 0.003 + 0.0015 + 0.03},
	}
	total := 0.0
	for i, c := range calls {
		up.reply = usageReply(c.usage)
		body := chatOf("q")
		body["model"] = "sonnet"
		if code, out := g.do("POST", "/v1/chat/completions", body, bearer(id.token(t, "corp"))...); code != 200 {
			t.Fatalf("call %d: %d %s", i, code, out)
		}
		total += c.want
		var rows []billedRow
		eventually(t, "usage row", func() bool { rows = g.billedFor("corp"); return len(rows) == i+1 })
		sum := 0.0
		for _, r := range rows {
			sum += r.cost
		}
		if math.Abs(sum-total) > 1e-9 {
			t.Fatalf("call %d: billed %.8f in all, want %.8f", i, sum, total)
		}
	}
}

func TestBilling_BadPriceTiersAreRefused(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.routePriced(up, "m1", "gpt-4o", "openai_compat", gpt4o)
	for _, bad := range []any{
		[]any{map[string]any{"above_input_tokens": 0, "cost_per_1k_input_tokens": 0.006}},
		[]any{map[string]any{"above_input_tokens": 1000}, map[string]any{"above_input_tokens": 1000}},
		[]any{map[string]any{"above_input_tokens": 1000, "cost_per_1k_input_tokens": 6}},
		[]any{map[string]any{"above_input_tokens": 1000, "input": 0.006}},
		"nope",
	} {
		if code, out := g.do("PATCH", "/admin/models/m1", map[string]any{"price_tiers": bad}, g.adminAuth...); code != 400 {
			t.Fatalf("%v accepted: %d %s", bad, code, out)
		}
	}
	if code, _ := g.do("PATCH", "/admin/models/m1", map[string]any{"cost_per_web_search": -1}, g.adminAuth...); code != 400 {
		t.Fatal("a negative search price was accepted")
	}
}

func TestBilling_APriceChangedAfterACallAppliesToTheNextOne(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.routePriced(up, "m1", "gpt-4o", "openai_compat", gpt4o)
	up.reply = usageReply(map[string]any{"prompt_tokens": 1000, "completion_tokens": 100, "total_tokens": 1100})
	call := func(n int) float64 {
		if code, out := g.do("POST", "/v1/chat/completions", chatOf("q"), bearer(id.token(t, "corp"))...); code != 200 {
			t.Fatalf("%d %s", code, out)
		}
		var rows []billedRow
		eventually(t, "usage row", func() bool { rows = g.billedFor("corp"); return len(rows) == n })
		sum := 0.0
		for _, r := range rows {
			sum += r.cost
		}
		return sum
	}
	first := call(1)
	if code, out := g.do("PATCH", "/admin/models/m1", map[string]any{"cost_per_1k_input_tokens": 0.005, "cost_per_1k_output_tokens": 0.02}, g.adminAuth...); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	second := call(2) - first
	if math.Abs(second-(0.005+0.002)) > 1e-12 {
		t.Fatalf("the call after the change was billed %.8f, want %.8f at the new price (first call %.8f)", second, 0.007, first)
	}
}
