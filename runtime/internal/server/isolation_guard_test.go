package server

import (
	"net/http"
	"strings"
	"testing"
)

// Non-regression guard for the public API work: no endpoint of the
// conversation surface may let one user reach another user's session.
func TestIsolationGuard_ConversationSurfaceDeniesOtherUser(t *testing.T) {
	h := newAPIHarness(t)
	code, body := h.do(t, "POST", "/api/apps/app-1/sessions", "user-A", `{"title":"A"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var created map[string]any
	decodeBody(t, body, &created)
	sid := created["session_id"].(string)
	seedConversation(t, h, sid, 2)

	base := "/api/apps/app-1/sessions/" + sid
	if code, body := h.do(t, "GET", base, "user-A", ""); code != http.StatusOK {
		t.Fatalf("owner must still read its session: %d %s", code, body)
	}

	cases := []struct{ method, path, body string }{
		{"GET", base, ""},
		{"GET", base + "/model", ""},
		{"PUT", base + "/model", `{"model":"x"}`},
		{"GET", base + "/history", ""},
		{"GET", base + "/events", ""},
		{"GET", base + "/state", ""},
		{"GET", base + "/memory", ""},
		{"GET", base + "/agents", ""},
		{"GET", base + "/queue", ""},
		{"POST", base + "/messages", `{"text":"hi"}`},
		{"POST", base + "/abort", `{}`},
		{"POST", base + "/compact", `{}`},
		{"GET", base + "/tasks", ""},
		{"POST", base + "/fork", `{}`},
		{"GET", base + "/export", ""},
		{"DELETE", base, ""},
	}
	for _, c := range cases {
		code, body := h.do(t, c.method, c.path, "user-B", c.body)
		if code < 400 {
			t.Errorf("%s %s by another user: status=%d body=%.200s (must be denied)", c.method, strings.TrimPrefix(c.path, base), code, body)
		}
	}

	code, body = h.do(t, "GET", "/api/apps/app-1/sessions", "user-B", "")
	if code == http.StatusOK && strings.Contains(string(body), sid) {
		t.Errorf("another user's session list leaks %s", sid)
	}
	if code, _ := h.do(t, "GET", base, "user-A", ""); code != http.StatusOK {
		t.Errorf("owner lost access after the denied calls: %d", code)
	}
}
