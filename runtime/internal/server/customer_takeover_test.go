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

func TestTakeover_TheOwnerPausesTheAgentAnswersHimselfAndGivesItInstructions(t *testing.T) {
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
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	defer tg.Close()
	prev := telegramAPIBase
	telegramAPIBase = tg.URL
	defer func() { telegramAPIBase = prev }()

	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Get("/api/customers/threads", d.listCustomerThreads)
		r.Get("/api/customers/threads/{session_id}", d.getCustomerThread)
		r.Patch("/api/customers/threads/{session_id}", d.setCustomerThreadPaused)
		r.Post("/api/customers/threads/{session_id}/reply", d.replyToCustomer)
		r.Post("/api/customers/threads/{session_id}/note", d.noteToAgent)
	})
	ctxA, cancel := appendCtx(ctx)
	_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: "s-tg", AppID: "chat", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: "Telegram · Koffi"}})
	_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: "s-tg", AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "user", Content: "Vous faites un prix pour 50 sacs ?"}})
	cancel()
	line := models.TelegramLine{ID: "l1", UserID: "alice", AppID: "chat", BotID: "1", Username: "b", SecretToken: "s", Enabled: true, CreatedAt: time.Now()}
	d.gdb.Create(&line)
	d.ensureSecretStore().set("alice", tgSecretApp, tgTokenPrefix+"l1", "123:tok")
	d.gdb.Create(&models.TelegramThread{ID: "t1", LineID: "l1", UserID: "alice", ChatID: "4242", Name: "Koffi", SessionID: "s-tg", LastInbound: time.Now(), CreatedAt: time.Now()})

	if code, _ := h.do(t, "PATCH", "/api/customers/threads/s-tg", "bob", map[string]any{"paused": true}); code != 404 {
		t.Fatal("another business cannot take over this conversation")
	}
	if code, out := h.do(t, "PATCH", "/api/customers/threads/s-tg", "alice", map[string]any{"paused": true}); code != 200 || out["paused"] != true {
		t.Fatalf("the owner pauses the agent: %d %v", code, out)
	}
	if !d.threadPaused(ctx, "s-tg") {
		t.Fatal("the pause is kept")
	}
	_, out := h.do(t, "GET", "/api/customers/threads", "alice", nil)
	if !strings.Contains(fmtAny(out), `"paused":true`) {
		t.Fatalf("the list shows the paused conversation: %v", out)
	}
	code, out := h.do(t, "POST", "/api/customers/threads/s-tg/reply", "alice", map[string]any{"text": "Bonjour Koffi, pour 50 sacs je vous fais 16 000 l'unité."})
	if code != 200 {
		t.Fatalf("the owner answers the customer himself: %d %v", code, out)
	}
	mu.Lock()
	if len(sent) != 1 || sent[0]["chat_id"] != "4242" || !strings.Contains(fmtAny(sent[0]["text"]), "16 000") {
		t.Fatalf("the owner's answer reaches the customer's chat: %v", sent)
	}
	mu.Unlock()
	code, out = h.do(t, "POST", "/api/customers/threads/s-tg/note", "alice", map[string]any{"text": "S'il revient, livraison offerte."})
	if code != 200 || out["paused"] != true {
		t.Fatalf("an instruction is kept for the agent while it is paused: %d %v", code, out)
	}
	_, out = h.do(t, "GET", "/api/customers/threads/s-tg", "alice", nil)
	msgs := out["messages"].([]any)
	last2, last := msgs[len(msgs)-2].(map[string]any), msgs[len(msgs)-1].(map[string]any)
	if last2["role"] != "owner" || !strings.HasPrefix(fmtAny(last2["text"]), `"Bonjour Koffi`) {
		t.Fatalf("the owner's answer shows as his own message: %v", last2)
	}
	if last["role"] != "event" || last["event"] != "owner_note" || last["text"] != "S'il revient, livraison offerte." {
		t.Fatalf("the instruction shows as a note, never as a customer message: %v", last)
	}
	st, _ := d.sessionStore.State("s-tg")
	st.RLock()
	agentSees := st.Messages[len(st.Messages)-2].Content + st.Messages[len(st.Messages)-1].Content
	st.RUnlock()
	if !strings.Contains(agentSees, "owner answered the customer") || !strings.Contains(agentSees, "never show it to the customer") {
		t.Fatalf("the agent knows what the owner did: %q", agentSees)
	}
	if code, _ := h.do(t, "POST", "/api/customers/threads/s-tg/reply", "alice", map[string]any{"text": "  "}); code != 400 {
		t.Fatal("an empty answer is refused")
	}
	h.do(t, "PATCH", "/api/customers/threads/s-tg", "alice", map[string]any{"paused": false})
	if d.threadPaused(ctx, "s-tg") {
		t.Fatal("the owner hands the conversation back to the agent")
	}
	for _, note := range []string{"[the customer sent a photo with this caption] La même en rouge ?", "[the customer opened the chat with the company's Telegram bot: welcome them as a first contact]"} {
		ctxA, cancel := appendCtx(ctx)
		_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventUserMessage, SessionID: "s-tg", AppID: "chat", UserID: "alice", Message: &sessionstore.MessagePayload{Role: "user", Content: note}})
		cancel()
	}
	_, out = h.do(t, "GET", "/api/customers/threads/s-tg", "alice", nil)
	msgs = out["messages"].([]any)
	photo, opened := msgs[len(msgs)-2].(map[string]any), msgs[len(msgs)-1].(map[string]any)
	if photo["event"] != "photo" || photo["text"] != "La même en rouge ?" || opened["event"] != "opened" || opened["text"] != "" {
		t.Fatalf("the owner reads what the customer did and said, never what the server told the agent: %v %v", photo, opened)
	}
}
