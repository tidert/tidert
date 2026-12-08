package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
)

func createSessionAs(t *testing.T, d *Daemon, user, sid string) int {
	t.Helper()
	router := chi.NewRouter()
	router.Post("/api/apps/{app_id}/sessions", d.createSession)
	body, _ := json.Marshal(map[string]any{"session_id": sid, "title": "taken by " + user})
	req := httptest.NewRequest(http.MethodPost, "/api/apps/chat/sessions", bytes.NewReader(body))
	req = req.WithContext(withUserID(req.Context(), user))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec.Code
}

func TestCreateSession_AnotherUsersSessionIDIsRefused(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := quoteDaemon(t)
	appendMsg(t, d, "alice-sess", "chat", sessionstore.EventUserMessage, "user", "private", nil)

	if code := createSessionAs(t, d, "bob", "alice-sess"); code != http.StatusConflict {
		t.Fatalf("bob reusing alice's session id: want 409, got %d", code)
	}
	state, err := d.sessionStore.State("alice-sess")
	if err != nil {
		t.Fatal(err)
	}
	state.RLock()
	owner, title := state.UserID, state.Title
	state.RUnlock()
	if owner != "alice" || title == "taken by bob" {
		t.Fatalf("alice's session was touched: owner=%q title=%q", owner, title)
	}
	if code := createSessionAs(t, d, "bob", "bob-sess"); code >= 400 {
		t.Fatalf("bob creating his own session: got %d", code)
	}
}
