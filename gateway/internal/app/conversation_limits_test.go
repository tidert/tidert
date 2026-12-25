package app

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tidert/tidert/gateway/internal/config"
)

func TestPlans_AConversationStopsAtItsMessageLimitAndAFailedCallDoesNotCount(t *testing.T) {
	id := newIssuer(t)
	up := newUpstream(t)
	g := newGateway(t, func(c *config.Config) {
		id.trust(c)
		c.APIKeysEnabled = true
	})
	g.routeAs(up, "m1", "m1-upstream", id.token(t, "admin-1", "roles", []string{"admin"}))
	g.admin("POST", "/admin/quota/plans", map[string]any{
		"id": "short", "name": "Short", "quota_def": map[string]any{"messages_per_session": 2, "session_duration_seconds": 3600},
	})
	g.admin("PUT", "/admin/quota/users/lea", map[string]any{"plan_id": "short"})
	_, key := g.createKey(bearer(id.token(t, "lea")), "chat:write")
	call := func(sid string) (int, string) {
		code, _, out := g.post("/v1/chat/completions", chatOf("hi"), "Authorization", "Bearer "+key.Token, "X-Runtime-Session-Id", sid)
		return code, out
	}
	up.reply = func(w http.ResponseWriter, _ map[string]any) { w.WriteHeader(http.StatusInternalServerError) }
	if code, _ := call("a"); code == 200 {
		t.Fatal("the provider failed this call")
	}
	up.reply = jsonReplyUsage("ok", 1, 1)
	for i := range 2 {
		if code, out := call("a"); code != 200 {
			t.Fatalf("message %d: %d %s", i+1, code, out)
		}
	}
	code, out := call("a")
	var body struct {
		Error  struct{ Type string } `json:"error"`
		Detail struct {
			Reason string
			Metric string
			Limit  float64
		} `json:"detail"`
	}
	_ = json.Unmarshal([]byte(out), &body)
	if code != 429 || body.Error.Type != "session_messages_exceeded" || body.Detail.Metric != "messages_per_session" || body.Detail.Limit != 2 {
		t.Fatalf("a third message in the conversation must be refused: %d %s", code, out)
	}
	if code, out := call("b"); code != 200 {
		t.Fatalf("a new conversation is served: %d %s", code, out)
	}
	if code, _, out := g.post("/admin/quota/plans", map[string]any{"id": "bad", "name": "Bad", "quota_def": map[string]any{"messages_per_session": -1}}, g.adminAuth...); code != 400 {
		t.Fatalf("a negative limit is refused: %d %s", code, out)
	}
}
