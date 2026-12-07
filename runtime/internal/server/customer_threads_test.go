package server

import (
	"context"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func TestCustomerThreads_TheOwnerSeesEachCustomerConversationAcrossChannels(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.WhatsAppThread{}, &models.TelegramThread{}); err != nil {
		t.Fatal(err)
	}
	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Get("/api/customers/threads", d.listCustomerThreads)
		r.Get("/api/customers/threads/{session_id}", d.getCustomerThread)
	})
	say := func(sid, role, text string) {
		ctxA, cancel := appendCtx(ctx)
		defer cancel()
		ev := sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: sid, AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: role, Content: text}}
		if role == "assistant" {
			ev.Type = sessionstore.EventAssistantMessage
		}
		if _, err := d.sessionStore.AppendDurable(ctxA, ev); err != nil {
			t.Fatal(err)
		}
	}
	for _, sid := range []string{"s-wa", "s-tg", "s-bob"} {
		ctxA, cancel := appendCtx(ctx)
		_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: "chat", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: sid}})
		cancel()
	}
	now := time.Now().UTC()
	d.gdb.Create(&models.WhatsAppThread{ID: "w1", LineID: "l", UserID: "alice", Customer: "2250707070707", Name: "Awa", SessionID: "s-wa", LastInbound: now.Add(-time.Hour), CreatedAt: now})
	d.gdb.Create(&models.TelegramThread{ID: "t1", LineID: "l", UserID: "alice", ChatID: "42", Name: "Koffi", SessionID: "s-tg", LastInbound: now, CreatedAt: now})
	d.gdb.Create(&models.TelegramThread{ID: "t2", LineID: "l", UserID: "bob", ChatID: "43", Name: "Other", SessionID: "s-bob", LastInbound: now, CreatedAt: now})
	say("s-wa", "user", "Je veux 2 cartons de lait")
	say("s-wa", "user", "[payment received: 5 000 XOF]")
	say("s-wa", "assistant", "Merci Awa, paiement reçu !")
	say("s-tg", "user", "Vous livrez à Cocody ?")

	code, out := h.do(t, "GET", "/api/customers/threads", "alice", nil)
	threads, _ := out["threads"].([]any)
	if code != 200 || len(threads) != 2 {
		t.Fatalf("both channels, only this owner's: %d %v", code, out)
	}
	first, second := threads[0].(map[string]any), threads[1].(map[string]any)
	if first["channel"] != "telegram" || first["name"] != "Koffi" || first["preview"] != "Vous livrez à Cocody ?" {
		t.Fatalf("the latest conversation first, with its last message: %v", first)
	}
	if second["contact"] != "+2250707070707" || second["preview"] != "Merci Awa, paiement reçu !" {
		t.Fatalf("the customer's number and last message: %v", second)
	}
	code, out = h.do(t, "GET", "/api/customers/threads/s-wa", "alice", nil)
	msgs, _ := out["messages"].([]any)
	if code != 200 || len(msgs) != 3 || msgs[1].(map[string]any)["role"] != "event" || msgs[1].(map[string]any)["event"] != "payment_received" || msgs[2].(map[string]any)["role"] != "assistant" {
		t.Fatalf("the conversation reads like a chat, system notes set apart: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", "/api/customers/threads/s-bob", "alice", nil); code != 404 {
		t.Fatal("another owner's customer stays private")
	}
}
