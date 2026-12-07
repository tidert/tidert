package server

import "testing"

func TestSessionPath_NamesTheAppAndTheConversation(t *testing.T) {
	for path, want := range map[string][2]string{
		"/api/apps/kora/sessions/s1":                        {"kora", "s1"},
		"/api/apps/kora/sessions/s1/messages":               {"kora", "s1"},
		"/api/apps/kora/sessions/s1/tools/execute":          {"kora", "s1"},
		"/api/apps/kora/sessions/s1/workspace/files/a/b.go": {"kora", "s1"},
		"/api/apps/kora/sessions/p::agent::x/history":       {"kora", "p::agent::x"},
	} {
		app, sid, ok := sessionPath(path)
		if !ok || app != want[0] || sid != want[1] {
			t.Errorf("%s → %q %q %v", path, app, sid, ok)
		}
	}
	for _, path := range []string{"/api/apps/kora/sessions", "/api/apps/kora/sessions/", "/api/apps/kora/sessions/search", "/api/apps/kora/manifest", "/v1/conversations/s1"} {
		if _, _, ok := sessionPath(path); ok {
			t.Errorf("%s was read as a conversation", path)
		}
	}
}
