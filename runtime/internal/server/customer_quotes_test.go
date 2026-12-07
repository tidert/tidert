package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func TestCustomerQuotes_EveryReplyToAMessageShowsItsQuoteAndTheOwnersReachesTheCustomerQuoted(t *testing.T) {
	t.Setenv("FLUXRT_CHANNEL_REFS", "on")
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.TelegramLine{}, &models.TelegramThread{}, &models.WhatsAppThread{}, &models.CustomerThreadControl{}, &models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sent []map[string]any
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			mu.Lock()
			sent = append(sent, b)
			mu.Unlock()
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":900}}`)
	}))
	defer tg.Close()
	prev := telegramAPIBase
	telegramAPIBase = tg.URL
	defer func() { telegramAPIBase = prev }()
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/customers/threads/{session_id}", d.getCustomerThread)
		r.Post("/api/customers/threads/{session_id}/reply", d.replyToCustomer)
	})
	ctxA, cancel := appendCtx(ctx)
	_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: "s-tg", AppID: "chat", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: "Koffi"}})
	cancel()
	d.gdb.Create(&models.TelegramLine{ID: "l1", UserID: "alice", AppID: "chat", BotID: "1", Username: "b", SecretToken: "s", Enabled: true, CreatedAt: time.Now()})
	d.ensureSecretStore().set("alice", tgSecretApp, tgTokenPrefix+"l1", "123:tok")
	d.gdb.Create(&models.TelegramThread{ID: "t1", LineID: "l1", UserID: "alice", ChatID: "4242", Name: "Koffi", SessionID: "s-tg", LastInbound: time.Now(), CreatedAt: time.Now()})

	first, err := d.appendCustomerMessageIn(ctx, "s-tg", "chat", "alice", chanIn{ID: chanKey("tg", "10")}, "La robe rouge est dispo ?", nil)
	if err != nil {
		t.Fatal(err)
	}
	first-- // the ref note follows the customer's message
	if _, err := d.appendCustomerMessageIn(ctx, "s-tg", "chat", "alice", chanIn{ID: chanKey("tg", "11"), Quoted: chanKey("tg", "10")}, "En taille M", nil); err != nil {
		t.Fatal(err)
	}
	ctxA, cancel = appendCtx(ctx)
	_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: "s-tg", AppID: "chat", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "assistant", Content: "↩#" + itoa(first) + " Oui, il nous en reste deux."}})
	cancel()

	if code, out := h.do(t, "POST", "/api/customers/threads/s-tg/reply", "alice", map[string]any{"text": "Je vous la mets de côté", "reply_to": first}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	mu.Lock()
	quoted := len(sent) == 1 && fmtAny(sent[0]["reply_parameters"]) != "" && strings.Contains(fmtAny(sent[0]["reply_parameters"]), "10")
	mu.Unlock()
	if !quoted {
		t.Fatalf("the owner's answer reaches the customer as a reply to their message: %v", sent)
	}

	_, out := h.do(t, "GET", "/api/customers/threads/s-tg", "alice", nil)
	var customer2, agent, owner map[string]any
	for _, raw := range out["messages"].([]any) {
		m := raw.(map[string]any)
		switch {
		case m["text"] == "En taille M":
			customer2 = m
		case m["role"] == "assistant":
			agent = m
		case m["role"] == "owner":
			owner = m
		}
	}
	seqOf := func(m map[string]any) any {
		if m == nil || m["reply_to"] == nil {
			return nil
		}
		return m["reply_to"].(map[string]any)["seq"]
	}
	want := float64(first)
	if seqOf(customer2) != want || customer2["reply_to"].(map[string]any)["who"] != "customer" {
		t.Fatalf("the customer's reply to their own message shows its quote: %v", customer2)
	}
	if seqOf(agent) != want || strings.Contains(fmtAny(agent["text"]), "↩") {
		t.Fatalf("the agent's reply shows the message it answers, the marker gone: %v", agent)
	}
	if seqOf(owner) != want || owner["text"] != "Je vous la mets de côté" {
		t.Fatalf("the owner's reply shows the message it answers: %v", owner)
	}
}
