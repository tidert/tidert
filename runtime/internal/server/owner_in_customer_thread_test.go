package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func TestOwnerInCustomerThread_TheOwnerIsNeverTakenForTheCustomer(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.WhatsAppThread{}, &models.WhatsAppLine{}, &models.CustomerThreadControl{}); err != nil {
		t.Fatal(err)
	}
	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Post("/api/apps/{app_id}/sessions/{session_id}/messages", d.postMessage)
	})
	sid := "s-wa-owner"
	c, cancel := appendCtx(ctx)
	_, _ = d.sessionStore.AppendDurable(c, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: "ava", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: "WhatsApp · Awa"}})
	cancel()
	d.gdb.Create(&models.WhatsAppLine{ID: "l1", UserID: "alice", AppID: "ava", PhoneNumberID: "PN", VerifyToken: "v", Enabled: false, CreatedAt: time.Now()})
	d.gdb.Create(&models.WhatsAppThread{ID: "t1", LineID: "l1", UserID: "alice", Customer: "2250707070707", SessionID: sid, LastInbound: time.Now(), CreatedAt: time.Now()})

	last := func() sessionstore.Message {
		st, _ := d.sessionStore.State(sid)
		st.RLock()
		defer st.RUnlock()
		return st.Messages[len(st.Messages)-1]
	}
	code, out := h.do(t, "POST", "/api/apps/ava/sessions/"+sid+"/messages", "alice", map[string]any{"content": "Fais-lui 10% si elle prend deux"})
	if code != http.StatusOK || out["note_to_seller"] != true || !strings.HasPrefix(last().Content, ownerNotePrefix) {
		t.Fatalf("without taking over, what the owner writes is an instruction to the agent the customer never sees: %d %v %q", code, out, last().Content)
	}
	d.gdb.Create(&models.CustomerThreadControl{SessionID: sid, UserID: "alice", Paused: true, UpdatedAt: time.Now()})
	code, out = h.do(t, "POST", "/api/apps/ava/sessions/"+sid+"/messages", "alice", map[string]any{"content": "Bonjour Awa, c'est le patron"})
	if code != http.StatusBadGateway || strings.Contains(last().Content, "c'est le patron") {
		t.Fatalf("once the owner took over, the message goes to the customer as the owner (here the line is off, so it is refused), never to the agent as the customer: %d %v", code, out)
	}
	summaries := []sessionSummary{{SessionID: sid}, {SessionID: "s-owner-chat"}}
	if got := d.hideCustomerThreads(ctx, "alice", summaries); len(got) != 1 || got[0].SessionID != "s-owner-chat" {
		t.Fatalf("the agent's page lists the owner's own chats, never a customer conversation: %+v", got)
	}
}
