package app

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"testing"

	"github.com/tidert/tidert/gateway/internal/config"
)

// usageCostReply answers like OpenRouter: usage.cost is what the call cost.
func usageCostReply(stream bool, cost float64) func(http.ResponseWriter, map[string]any) {
	usage := map[string]any{"prompt_tokens": 1000, "completion_tokens": 100, "total_tokens": 1100, "cost": cost}
	if !stream {
		return func(w http.ResponseWriter, _ map[string]any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "gen-1", "object": "chat.completion", "created": 1, "model": "x",
				"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "hi"}, "finish_reason": "stop"}},
				"usage":   usage})
		}
	}
	last := finishChunk("gen-1", 0, 0)
	last["usage"] = usage
	return sse(textChunk("gen-1", "hi"), last)
}

// vercelReply answers like Vercel AI Gateway: the cost rides in
// provider_metadata.gateway, next to the message or the last delta.
func vercelReply(stream bool, cost string) func(http.ResponseWriter, map[string]any) {
	var inference float64
	fmt.Sscan(cost, &inference)
	meta := map[string]any{"gateway": map[string]any{"cost": cost, "marketCost": cost, "surchargeCost": "0.0001", "gatewayCost": addSurcharge(cost)}}
	usage := map[string]any{"prompt_tokens": 1000, "completion_tokens": 100, "total_tokens": 1100, "cost": inference}
	if !stream {
		return func(w http.ResponseWriter, _ map[string]any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "gen_01ABC", "object": "chat.completion", "created": 1, "model": "x",
				"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "hi", "provider_metadata": meta}, "finish_reason": "stop"}},
				"usage":   usage})
		}
	}
	last := finishChunk("gen_01ABC", 0, 0)
	last["choices"].([]any)[0].(map[string]any)["delta"] = map[string]any{"provider_metadata": meta}
	last["usage"] = usage
	return sse(textChunk("gen_01ABC", "hi"), last)
}

func TestBilling_TheCostTheProviderReportsIsWhatIsBilled(t *testing.T) {
	listPrice := (1000*2.50 + 100*10.00) / 1e6
	for _, tc := range []struct {
		name   string
		inline bool
		reply  func(bool) func(http.ResponseWriter, map[string]any)
		billed float64
	}{
		{"usage.cost", false, func(s bool) func(http.ResponseWriter, map[string]any) { return usageCostReply(s, 0.004321) }, 0.004321},
		{"vercel", true, func(s bool) func(http.ResponseWriter, map[string]any) { return vercelReply(s, "0.0038500") }, 0.00395},
		{"none", false, func(s bool) func(http.ResponseWriter, map[string]any) { return jsonOrStream(s) }, listPrice},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", tc.name, stream), func(t *testing.T) {
				id := newIssuer(t)
				up := newUpstream(t)
				up.inlineCost = tc.inline
				g := newGateway(t, func(c *config.Config) { id.trust(c) })
				g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
				g.routePriced(up, "m1", "gpt-4o", "openai_compat", gpt4o)
				up.reply = tc.reply(stream)
				body := chatOf("hello")
				body["stream"] = stream
				if code, out := g.do("POST", "/v1/chat/completions", body, bearer(id.token(t, "corp"))...); code != 200 {
					t.Fatalf("%d %s", code, out)
				}
				var rows []billedRow
				eventually(t, "usage row", func() bool { rows = g.billedFor("corp"); return len(rows) == 1 })
				if math.Abs(rows[0].cost-tc.billed) > 1e-12 {
					t.Fatalf("billed %.8f, want %.8f", rows[0].cost, tc.billed)
				}
				var capState struct {
					Spent float64 `json:"spent_usd"`
				}
				_, out := g.do("GET", "/admin/cost-cap", nil, g.adminAuth...)
				_ = json.Unmarshal(out, &capState)
				if math.Abs(capState.Spent-tc.billed) > 1e-12 {
					t.Fatalf("the global spend counts %.8f, want %.8f", capState.Spent, tc.billed)
				}
			})
		}
	}
}

func jsonOrStream(stream bool) func(http.ResponseWriter, map[string]any) {
	if stream {
		return sse(textChunk("chatcmpl-1", "hi"), finishChunk("chatcmpl-1", 1000, 100))
	}
	return jsonReplyUsage("hi", 1000, 100)
}

func addSurcharge(cost string) string {
	var c float64
	fmt.Sscan(cost, &c)
	return fmt.Sprintf("%.8f", c+0.0001)
}

func TestBilling_TurningOnInlineCostFromTheAdminTakesEffectAtOnce(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.routePriced(up, "m1", "gpt-4o", "openai_compat", gpt4o)
	up.reply = vercelReply(false, "0.0038500")
	call := func(want int) []billedRow {
		if code, out := g.do("POST", "/v1/chat/completions", chatOf("hello"), bearer(id.token(t, "corp"))...); code != 200 {
			t.Fatalf("%d %s", code, out)
		}
		var rows []billedRow
		eventually(t, "usage row", func() bool { rows = g.billedFor("corp"); return len(rows) == want })
		return rows
	}
	if rows := call(1); math.Abs(rows[0].cost-0.00385) > 1e-12 {
		t.Fatalf("before: billed %.8f, want the usage cost", rows[0].cost)
	}
	if code, out := g.do("PATCH", "/admin/providers/fake1openaicompat", map[string]any{"metadata": map[string]any{"inline_cost": true}}, g.adminAuth...); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	rows := call(2)
	total := rows[0].cost + rows[1].cost
	if math.Abs(total-(0.00385+0.00395)) > 1e-12 {
		t.Fatalf("after: billed %.8f in all, want the debited total on the second call", total)
	}
}
