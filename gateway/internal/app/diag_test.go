package app

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
)

func TestDiag_ATestCallReachesTheRouteItNamesWithTheWholeConversation(t *testing.T) {
	first, second := newUpstream(t), newUpstream(t)
	g := newGateway(t, nil)
	g.route(first, "m1", "up-model")
	g.routeExtra(second, "m1", "up-model", 2)
	first.reply, second.reply = jsonReply("from first"), jsonReply("from second")

	var routes struct {
		Rows []struct {
			ID       string `json:"id"`
			Priority int    `json:"priority"`
		} `json:"rows"`
	}
	code, out := g.do("GET", "/admin/routes", nil, g.adminAuth...)
	if code != 200 || json.Unmarshal(out, &routes) != nil {
		t.Fatalf("routes: %d %s", code, out)
	}
	pinned := ""
	for _, r := range routes.Rows {
		if r.Priority == 2 {
			pinned = r.ID
		}
	}
	if pinned == "" {
		t.Fatalf("no second route in %s", out)
	}

	res := g.admin("POST", "/admin/diag/quick-chat", map[string]any{"route_id": pinned, "system": "Answer in one word.", "message": "hi", "max_tokens": 10})
	if res["ok"] != true || res["response_preview"] != "from second" || res["route_id"] != pinned || res["model_alias"] != "m1" {
		t.Fatalf("a pinned test call must reach its own route: %v", res)
	}
	if first.count() != 0 || second.count() != 1 {
		t.Fatalf("first called %d times, second %d", first.count(), second.count())
	}
	msgs, _ := second.last()["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["content"] != "hi" {
		t.Fatalf("the system prompt must be sent: %v", msgs)
	}

	res = g.admin("POST", "/admin/diag/routes/"+pinned+"/test", nil)
	if res["ok"] != true || second.count() != 2 || first.count() != 0 || res["model_alias"] != "m1" || res["input_tokens"] != float64(9) {
		t.Fatalf("testing a route must use that route's key: %v (first %d, second %d)", res, first.count(), second.count())
	}

	res = g.admin("POST", "/admin/diag/quick-chat", map[string]any{"model": "m1", "message": "hi", "max_tokens": 10})
	want := 9*0.0025/1000 + 4*0.01/1000
	if c, _ := res["cost_usd"].(float64); res["ok"] != true || math.Abs(c-want) > 1e-6 || first.count() != 1 {
		t.Fatalf("by model: %v, want cost %v", res, want)
	}

	first.reply = status(401, `{"error":{"message":"bad key","type":"invalid_request_error"}}`)
	res = g.admin("POST", "/admin/diag/quick-chat", map[string]any{"model": "m1", "message": "hi", "max_tokens": 10})
	if res["ok"] != false || res["upstream_status"] != float64(401) || res["error"] == nil {
		t.Fatalf("a refused key must say so with the provider's status: %v", res)
	}

	for _, c := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"model": "nope", "message": "hi", "max_tokens": 10}, http.StatusNotFound},
		{map[string]any{"model": "m1", "message": "hi", "max_tokens": 10, "tools": []any{map[string]any{"type": "function"}}}, http.StatusBadRequest},
		{map[string]any{"model": "m1", "message": "hi", "max_tokens": 0}, http.StatusBadRequest},
		{map[string]any{"route_id": "00000000-0000-4000-8000-000000000000", "message": "hi", "max_tokens": 10}, http.StatusNotFound},
	} {
		if code, out := g.do("POST", "/admin/diag/quick-chat", c.body, g.adminAuth...); code != c.want {
			t.Fatalf("%v: %d %s", c.body, code, out)
		}
	}
}

func TestDiag_AProviderThatCannotBeReachedHasNoHTTPStatus(t *testing.T) {
	gone := newUpstream(t)
	g := newGateway(t, nil)
	g.route(gone, "m1", "up-model")
	gone.srv.Close()
	res := g.admin("POST", "/admin/diag/quick-chat", map[string]any{"model": "m1", "message": "hi", "max_tokens": 10})
	if res["ok"] != false || res["error_class"] != "connection" || res["upstream_status"] != nil || !strings.Contains(res["error"].(string), "refused") {
		t.Fatalf("the provider never answered, so no status may be reported: %v", res)
	}
}

func TestDiag_ReloadAndSystemSayWhatTheyFound(t *testing.T) {
	u := newUpstream(t)
	g := newGateway(t, nil)
	g.route(u, "m1", "up-model")
	res := g.admin("POST", "/admin/diag/refresh-cache", nil)
	cache, _ := res["cache"].(map[string]any)
	if res["ok"] != true || cache["routes"] != float64(1) || cache["credentials"] != float64(1) || res["instance"] == "" {
		t.Fatalf("reload: %v", res)
	}
	sys := g.admin("GET", "/admin/diag/system", nil)
	checks, _ := sys["checks"].([]any)
	if sys["db_ok"] != true || len(checks) < 4 {
		t.Fatalf("system: %v", sys)
	}
	for _, c := range checks {
		m := c.(map[string]any)
		if m["ok"] != true {
			t.Fatalf("a configured gateway must pass %v", m)
		}
	}
	if code, _ := g.do("POST", "/admin/diag/quick-transcribe", nil, g.adminAuth...); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Fatalf("the transcribe stub answered %d", code)
	}
}

func TestDiag_ATestCallIsInUsageAsADiagnostic(t *testing.T) {
	u := newUpstream(t)
	g := newGateway(t, nil)
	g.route(u, "m1", "up-model")
	u.reply = jsonReply("ok")
	if code, out := g.do("POST", "/admin/diag/quick-chat", map[string]any{"model": "m1", "message": "hi", "max_tokens": 10}, "X-Runtime-User-Id", "ops"); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	var kind string
	var prompt, completion int
	var billed float64
	eventually(t, "the test call in usage", func() bool {
		return g.pool.QueryRow(context.Background(), `SELECT kind, prompt_tokens, completion_tokens, total_cost_usd FROM gateway_usage_events WHERE user_id = 'ops'`).Scan(&kind, &prompt, &completion, &billed) == nil
	})
	want := 9*0.0025/1000 + 4*0.01/1000
	if kind != "diagnostic" || prompt != 9 || completion != 4 || math.Abs(billed-want) > 1e-6 {
		t.Fatalf("usage row: kind %q, %d+%d tokens, $%v (want $%v)", kind, prompt, completion, billed, want)
	}
}
