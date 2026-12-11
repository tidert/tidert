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

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestTelegram_ACustomerWritesToTheBotAndTheAgentAnswers(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.TelegramLine{}, &models.TelegramThread{}, &models.WhatsAppSeen{}, &models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	calls := map[string][]map[string]any{}
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Path, "/")
		method := parts[len(parts)-1]
		if parts[1] != "bot123:good" {
			_, _ = io.WriteString(w, `{"ok":false,"description":"Unauthorized"}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls[method] = append(calls[method], body)
		mu.Unlock()
		if method == "getMe" {
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":777,"first_name":"Maison Awa","username":"maison_awa_bot"}}`)
			return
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
		r.Post("/api/telegram/lines", d.createTelegramLine)
	})
	h.mux.Post("/api/public/telegram/{line_id}", d.telegramInbound)

	code, out := h.do(t, "POST", "/api/telegram/lines", "alice", map[string]any{"bot_token": "123:bad"})
	if code != 400 || !strings.Contains(fmtAny(out), "Unauthorized") {
		t.Fatalf("a wrong bot token is refused with Telegram's reason: %d %v", code, out)
	}
	code, out = h.do(t, "POST", "/api/telegram/lines", "alice", map[string]any{"bot_token": "123:good", "app_id": "chat"})
	if code != 201 || out["link"] != "https://t.me/maison_awa_bot" || strings.Contains(fmtAny(out), "123:good") {
		t.Fatalf("the bot is connected, its link shown, its token never: %d %v", code, out)
	}
	lineID := out["id"].(string)
	mu.Lock()
	hook := calls["setWebhook"][0]
	mu.Unlock()
	if !strings.HasSuffix(hook["url"].(string), "/api/public/telegram/"+lineID) || hook["secret_token"] == "" {
		t.Fatalf("Telegram is told where to send messages, with a secret: %v", hook)
	}
	secret := hook["secret_token"].(string)

	post := func(token, body string) int {
		req := httptest.NewRequest("POST", "/api/public/telegram/"+lineID, strings.NewReader(body))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", token)
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		return rec.Code
	}
	msg := `{"update_id":10,"message":{"from":{"first_name":"Awa","last_name":"Koné"},"chat":{"id":4242,"type":"private"},"text":"Vous avez du lait ?"}}`
	if post("forged", msg) != 403 {
		t.Fatal("an update without the bot's secret is refused")
	}
	if post(secret, msg) != 200 || post(secret, msg) != 200 {
		t.Fatal("Telegram's update is accepted")
	}
	if post(secret, `{"update_id":11,"message":{"from":{"first_name":"G"},"chat":{"id":-99,"type":"group"},"text":"spam"}}`) != 200 {
		t.Fatal("group updates are acknowledged")
	}
	var th models.TelegramThread
	for i := 0; i < 200; i++ {
		if d.gdb.Where("line_id = ?", lineID).Limit(1).Find(&th); th.ID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if th.ChatID != "4242" || th.Name != "Awa Koné" {
		t.Fatalf("the customer gets their own conversation: %+v", th)
	}
	var n int64
	d.gdb.Model(&models.TelegramThread{}).Count(&n)
	if n != 1 {
		t.Fatalf("group chats are ignored: %d threads", n)
	}
	var st *sessionstore.SessionState
	for i := 0; i < 200; i++ {
		if st, _ = d.sessionStore.State(th.SessionID); st != nil {
			st.RLock()
			k := len(st.Messages)
			st.RUnlock()
			if k > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	st.RLock()
	users := 0
	for _, m := range st.Messages {
		if m.Role == "user" && m.Content == "Vous avez du lait ?" {
			users++
		}
	}
	extra := st.ContextExtra
	st.RUnlock()
	if users != 1 || !strings.Contains(extra, "ONE CUSTOMER") {
		t.Fatalf("the message reaches the agent once, and it knows it talks on Telegram: %d %q", users, extra)
	}

	ctxA, cancel := appendCtx(ctx)
	_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: th.SessionID, AppID: "chat", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Bonjour Awa, oui : 1 500 FCFA le litre."}})
	cancel()
	d.telegramReplyAfterTurn(ctx, th.SessionID)
	d.telegramReplyAfterTurn(ctx, th.SessionID)
	mu.Lock()
	sent := calls["sendMessage"]
	typing := len(calls["sendChatAction"])
	mu.Unlock()
	if len(sent) != 1 || sent[0]["chat_id"] != "4242" || !strings.Contains(fmtAny(sent[0]["text"]), "1 500 FCFA") {
		t.Fatalf("the agent's answer goes back once, in the customer's chat: %v", sent)
	}
	if typing == 0 {
		t.Fatal("the customer sees the bot typing while the agent works")
	}
	if got := tgMessageText(&tgUpdate{Message: &tgMessage{Text: "/start"}}); !strings.Contains(got, "first contact") {
		t.Fatalf("/start becomes a greeting: %q", got)
	}
}
