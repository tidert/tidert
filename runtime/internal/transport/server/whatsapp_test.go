package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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

func TestWhatsApp_ACustomerWritesAndTheAgentAnswersInTheSameChat(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.WhatsAppLine{}, &models.WhatsAppThread{}, &models.WhatsAppSeen{}, &models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sent []map[string]any
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer EAAtoken" {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":{"message":"Invalid OAuth access token"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"display_phone_number":"+33 1 70 00 00 02","verified_name":"Boulangerie Martin"}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		sent = append(sent, body)
		mu.Unlock()
		_, _ = io.WriteString(w, `{"messages":[{"id":"wamid.out"}]}`)
	}))
	defer meta.Close()
	t.Setenv("WHATSAPP_API_BASE", meta.URL)
	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Post("/api/whatsapp/lines", d.createWhatsAppLine)
	})
	h.mux.Get("/api/public/whatsapp/{line_id}", d.whatsappVerify)
	h.mux.Post("/api/public/whatsapp/{line_id}", d.whatsappInbound)

	code, out := h.do(t, "POST", "/api/whatsapp/lines", "alice", map[string]any{"phone_number_id": "PN1", "access_token": "wrong", "app_secret": "s3cret", "identity": "@sarah"})
	if code != 400 || !strings.Contains(fmtAny(out), "Invalid OAuth") {
		t.Fatalf("a wrong token is refused with Meta's reason: %d %v", code, out)
	}
	code, out = h.do(t, "POST", "/api/whatsapp/lines", "alice", map[string]any{"phone_number_id": "PN1", "access_token": "EAAtoken", "app_secret": "s3cret", "identity": "@sarah"})
	if code != 201 || out["number"] != "+33 1 70 00 00 02" || out["app_id"] != "chat" || !strings.HasSuffix(out["webhook_url"].(string), "/api/public/whatsapp/"+out["id"].(string)) || out["verify_token"] == "" {
		t.Fatalf("the line is connected to the agent and gives Meta's webhook settings: %d %v", code, out)
	}
	if strings.Contains(fmtAny(out), "EAAtoken") || strings.Contains(fmtAny(out), "s3cret") {
		t.Fatalf("secrets are never shown back: %v", out)
	}
	lineID, verify := out["id"].(string), out["verify_token"].(string)

	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public/whatsapp/"+lineID+"?hub.mode=subscribe&hub.verify_token="+verify+"&hub.challenge=4242", nil))
	if rec.Code != 200 || rec.Body.String() != "4242" {
		t.Fatalf("Meta's verification is answered: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public/whatsapp/"+lineID+"?hub.mode=subscribe&hub.verify_token=nope&hub.challenge=4242", nil))
	if rec.Code != 403 {
		t.Fatalf("a wrong verify token is refused: %d", rec.Code)
	}

	payload := `{"entry":[{"changes":[{"value":{"metadata":{"phone_number_id":"PN1"},"contacts":[{"wa_id":"33612345678","profile":{"name":"Léa"}}],"messages":[{"id":"wamid.1","from":"33612345678","type":"text","text":{"body":"Vous livrez le dimanche ?"}}]}}]}]}`
	post := func(secret, body string) int {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		req := httptest.NewRequest("POST", "/api/public/whatsapp/"+lineID, strings.NewReader(body))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if post("forged", payload) != 403 {
		t.Fatal("a message not signed by Meta is refused")
	}
	if post("s3cret", payload) != 200 || post("s3cret", payload) != 200 {
		t.Fatal("Meta's message is accepted")
	}
	var th models.WhatsAppThread
	for i := 0; i < 200; i++ {
		if d.gdb.Where("line_id = ?", lineID).Limit(1).Find(&th); th.ID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if th.ID == "" || th.Customer != "33612345678" || th.Name != "Léa" {
		t.Fatalf("the customer gets their own conversation: %+v", th)
	}
	var st *sessionstore.SessionState
	for i := 0; i < 200; i++ {
		st, _ = d.sessionStore.State(th.SessionID)
		if st != nil {
			st.RLock()
			n := len(st.Messages)
			st.RUnlock()
			if n > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	st.RLock()
	users := 0
	for _, m := range st.Messages {
		if m.Role == "user" && m.Content == "Vous livrez le dimanche ?" {
			users++
		}
	}
	extra := st.ContextExtra
	st.RUnlock()
	if users != 1 || !strings.Contains(extra, "ONE CUSTOMER") || !strings.Contains(extra, "Léa") {
		t.Fatalf("the message reaches the agent once, and it knows it talks on WhatsApp: %d %q", users, extra)
	}

	ctxA, cancel := appendCtx(ctx)
	if _, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: th.SessionID, AppID: "chat", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Bonjour Léa, oui, nous livrons le dimanche matin."}}); err != nil {
		t.Fatal(err)
	}
	cancel()
	d.whatsappReplyAfterTurn(ctx, th.SessionID)
	d.whatsappReplyAfterTurn(ctx, th.SessionID)
	mu.Lock()
	got := sent
	mu.Unlock()
	if len(got) != 1 || got[0]["to"] != "33612345678" || !strings.Contains(fmtAny(got[0]["text"]), "nous livrons le dimanche") {
		t.Fatalf("the agent's answer goes back once, in the customer's chat: %v", got)
	}

	b := phoneBackend{d: d}
	if _, err := b.WhatsApp(ctx, "alice", "", "+33612345678", "Votre commande est prête."); err != nil {
		t.Fatalf("within 24 hours the company may write again: %v", err)
	}
	if _, err := b.WhatsApp(ctx, "alice", "", "+33699999999", "Bonjour"); err == nil || !strings.Contains(err.Error(), "24 hours") {
		t.Fatalf("a stranger is never written to first: %v", err)
	}
}

func fmtAny(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestWhatsApp_OnlyTheAgentsRepliesReachTheCustomerNeverHerToolPreambles(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	sid := "sess-preamble"
	ctx := context.Background()
	add := func(content string, tools []string) {
		ctxA, cancel := appendCtx(ctx)
		defer cancel()
		if _, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: sid, AppID: "ava", UserID: "alice",
			Message: &sessionstore.MessagePayload{Role: "assistant", Content: content, ToolCallIDs: tools}}); err != nil {
			t.Fatal(err)
		}
	}
	ctxA, cancel := appendCtx(ctx)
	_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: "ava", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: "t"}})
	cancel()
	add("Je regarde votre profil pour vous accueillir comme il faut.", []string{"call-1"})
	add("Bonjour Edwin, bienvenue chez nous.", nil)
	got, _ := d.assistantTextsSince(sid, 0)
	if b := humanBubbles(got, false); len(b) != 1 || b[0] != "Bonjour Edwin, bienvenue chez nous." {
		t.Fatalf("a preamble beside a tool call never reaches the customer when a reply follows: %q", b)
	}
	add("Je vérifie avec le patron et je reviens vers vous.", []string{"call-2"})
	got, _ = d.assistantTextsSince(sid, 2)
	if b := humanBubbles(got, false); len(b) != 1 || !strings.Contains(b[0], "je reviens vers vous") {
		t.Fatalf("when a turn has nothing else, its words are still sent so the customer is never left without an answer: %q", b)
	}
	add("Je regarde les frais de livraison et la dispo de la pointure 43.", []string{"call-3"})
	add("La pointure 43 est disponible. Pour Cocody, je demande le tarif au patron.", []string{"call-4"})
	add("En attendant, vous pouvez les mettre de côté ?", nil)
	got, _ = d.assistantTextsSince(sid, 3)
	if b := humanBubbles(got, false); len(b) != 2 || !strings.Contains(b[0], "La pointure 43 est disponible") || !strings.Contains(b[1], "En attendant") {
		t.Fatalf("a real answer written beside a tool call reaches the customer, only the preamble is dropped: %q", b)
	}
}
