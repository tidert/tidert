package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/tidert/tidert/gateway/internal/config"
)

func TestExperiments_LatencyPercentilesKeepTheNanoseconds(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.routeAs(up, "m1", "m1-upstream", id.token(t, "admin-1", "roles", []string{"admin"}))
	up.reply = jsonReplyUsage("ok", 1, 1)
	user := bearer(id.token(t, "c1"))
	for range 3 {
		h := append(append([]string{}, user...), "X-Runtime-Experiment", "exact", "X-Runtime-Variant", "a")
		if code, out := g.do("POST", "/v1/chat/completions", chatOf("hi"), h...); code != 200 {
			t.Fatalf("%d %s", code, out)
		}
	}
	ctx := context.Background()
	eventually(t, "three calls recorded", func() bool {
		var n int
		_ = g.pool.QueryRow(ctx, `SELECT COUNT(*) FROM gateway_usage_events WHERE experiment = 'exact'`).Scan(&n)
		return n == 3
	})
	if _, err := g.pool.Exec(ctx, `
		UPDATE gateway_usage_events SET latency_ns = CASE
			WHEN id = (SELECT MIN(id) FROM gateway_usage_events WHERE experiment = 'exact') THEN 1500123
			WHEN id = (SELECT MAX(id) FROM gateway_usage_events WHERE experiment = 'exact') THEN 3000789
			ELSE 2000456 END, latency_ms = 0
		WHERE experiment = 'exact'`); err != nil {
		t.Fatal(err)
	}
	_, out := g.do("GET", "/admin/experiments/exact", nil, g.adminAuth...)
	var body struct {
		Variants []struct {
			Variant  string
			Calls    int64 `json:"calls"`
			Sessions int64 `json:"sessions"`
			P50NS    int64 `json:"latency_p50_ns"`
			P95NS    int64 `json:"latency_p95_ns"`
			P50MS    int64 `json:"latency_p50_ms"`
		} `json:"variants"`
	}
	if err := json.Unmarshal(out, &body); err != nil || len(body.Variants) != 1 {
		t.Fatalf("%v %s", err, out)
	}
	v := body.Variants[0]
	if v.Calls != 3 || v.Sessions != 0 {
		t.Fatalf("%d calls in %d conversations, want 3 calls outside any conversation: %s", v.Calls, v.Sessions, out)
	}
	if v.P50NS != 2000456 || v.P95NS != 3000789 || v.P50MS != 2 {
		t.Fatalf("p50 %d ns, p95 %d ns, p50 %d ms; want 2000456, 3000789, 2: %s", v.P50NS, v.P95NS, v.P50MS, out)
	}
}

func TestDiagnostics_ATestCallSaysItsDurationInNanoseconds(t *testing.T) {
	up := newUpstream(t)
	g := newGateway(t, nil)
	g.route(up, "m1", "m1-upstream")
	up.reply = jsonReplyUsage("ok", 1, 1)
	code, out := g.do("POST", "/admin/diag/quick-chat", map[string]any{"model": "m1", "message": "hi", "max_tokens": 16}, g.adminAuth...)
	var body struct {
		MS int64 `json:"latency_ms"`
		NS int64 `json:"latency_ns"`
	}
	_ = json.Unmarshal(out, &body)
	if code != 200 || body.NS <= 0 || body.NS/1000000 != body.MS {
		t.Fatalf("%d %s", code, out)
	}
}
