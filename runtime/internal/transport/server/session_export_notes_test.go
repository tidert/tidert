package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

func TestSessionExport_NeverCarriesAnInstructionOrANote(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/apps/{app_id}/sessions/{session_id}/export", d.exportSession)
	})
	ctx := t.Context()
	add := func(ev sessionstore.Event) {
		ctxA, cancel := appendCtx(ctx)
		defer cancel()
		ev.SessionID, ev.AppID, ev.UserID = "s-exp", "chat", "alice"
		if _, err := d.sessionStore.AppendDurable(ctxA, ev); err != nil {
			t.Fatal(err)
		}
	}
	add(sessionstore.Event{Type: sessionstore.EventSessionStarted, Meta: &sessionstore.MetaPayload{Title: "t"}})
	add(sessionstore.Event{Type: sessionstore.EventUserMessage, Message: &sessionstore.MessagePayload{Role: "user", Content: "Bonjour, la robe en M ?"}})
	add(sessionstore.Event{Type: sessionstore.EventUserMessage, Message: &sessionstore.MessagePayload{Role: "user", Content: "[instruction from the owner: never go under 15 000]", Extra: map[string]any{sessionstore.ExtraInternalNote: true}}})
	add(sessionstore.Event{Type: sessionstore.EventAssistantMessage, Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Oui, elle est disponible."}})
	add(sessionstore.Event{Type: sessionstore.EventAssistantMessage, Message: &sessionstore.MessagePayload{Role: "assistant", Content: "NO_REPLY"}})
	for _, format := range []string{"json", "markdown"} {
		code, out := h.do(t, "GET", "/api/apps/chat/sessions/s-exp/export?format="+format, "alice", nil)
		raw, _ := json.Marshal(out)
		if code != 200 || !strings.Contains(string(raw), "la robe en M") || !strings.Contains(string(raw), "elle est disponible") {
			t.Fatalf("%s: the export carries the conversation: %d %.300s", format, code, raw)
		}
		for _, hidden := range []string{"15 000", "instruction from the owner", "NO_REPLY", "workdir"} {
			if strings.Contains(string(raw), hidden) {
				t.Fatalf("%s: the export shows %q", format, hidden)
			}
		}
	}
}
