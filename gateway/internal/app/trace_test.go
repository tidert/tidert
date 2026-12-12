package app

import (
	"encoding/json"
	"testing"

	"github.com/tidert/tidert/gateway/internal/config"
)

func TestTrace_TheCallsOfOneTracedTurnAreListedUnderItsTrace(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) { id.trust(c) })
	g.adminAuth = bearer(id.token(t, "admin-1", "roles", []string{"admin"}))
	g.routePriced(up, "m1", "gpt-4o", "openai_compat", gpt4o)
	up.reply = usageCostReply(false, 0.004)
	user := bearer(id.token(t, "c1"))
	traced := append(append([]string{}, user...), "traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", "X-Runtime-Session-Id", "s1")
	g.do("POST", "/v1/chat/completions", chatOf("first"), traced...)
	g.do("POST", "/v1/chat/completions", chatOf("second"), traced...)
	g.do("POST", "/v1/chat/completions", chatOf("untraced"), user...)

	var list struct {
		Items []struct {
			TraceID      *string `json:"trace_id"`
			ParentSpanID *string `json:"parent_span_id"`
			SessionID    *string `json:"session_id"`
		} `json:"items"`
	}
	eventually(t, "both traced calls", func() bool {
		_, out := g.do("GET", "/admin/usage/requests?trace_id=4bf92f3577b34da6a3ce929d0e0e4736", nil, g.adminAuth...)
		_ = json.Unmarshal(out, &list)
		return len(list.Items) == 2
	})
	for _, it := range list.Items {
		if it.ParentSpanID == nil || *it.ParentSpanID != "00f067aa0ba902b7" || it.SessionID == nil || *it.SessionID != "s1" {
			t.Fatalf("a traced call lost its parent or session: %+v", it)
		}
	}
	eventually(t, "all three calls", func() bool {
		_, out := g.do("GET", "/admin/usage/requests", nil, g.adminAuth...)
		_ = json.Unmarshal(out, &list)
		return len(list.Items) == 3
	})
}
