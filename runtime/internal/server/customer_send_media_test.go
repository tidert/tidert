package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/blobstore"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func TestSendMedia_TheOwnerSendsAPhotoAndAFileThroughALinkOnlyTheChannelCanUse(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	d.blobStore = blobstore.New(t.TempDir())
	if err := d.gdb.AutoMigrate(&models.TelegramLine{}, &models.TelegramThread{}, &models.WhatsAppThread{}, &models.CustomerThreadControl{}, &models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	calls := map[string]map[string]any{}
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		calls[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]] = b
		mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":7}}`)
	}))
	defer tg.Close()
	prev := telegramAPIBase
	telegramAPIBase = tg.URL
	defer func() { telegramAPIBase = prev }()
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/customers/threads/{session_id}", d.getCustomerThread)
		r.Post("/api/customers/threads/{session_id}/media", d.sendCustomerMedia)
	})
	h.mux.Get("/api/public/customer-media/{hash}", d.serveCustomerMedia)
	ctxA, cancel := appendCtx(ctx)
	_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: "s-tg", AppID: "chat", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: "Koffi"}})
	cancel()
	d.gdb.Create(&models.TelegramLine{ID: "l1", UserID: "alice", AppID: "chat", BotID: "1", Username: "b", SecretToken: "s", Enabled: true, CreatedAt: time.Now()})
	d.ensureSecretStore().set("alice", tgSecretApp, tgTokenPrefix+"l1", "123:tok")
	d.gdb.Create(&models.TelegramThread{ID: "t1", LineID: "l1", UserID: "alice", ChatID: "4242", Name: "Koffi", SessionID: "s-tg", LastInbound: time.Now(), CreatedAt: time.Now()})

	send := func(user, name, mime string, data []byte, caption string) (int, string) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		hdr := textproto.MIMEHeader{}
		hdr.Set("Content-Disposition", `form-data; name="file"; filename="`+name+`"`)
		hdr.Set("Content-Type", mime)
		part, _ := mw.CreatePart(hdr)
		_, _ = part.Write(data)
		_ = mw.WriteField("caption", caption)
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/customers/threads/s-tg/media", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-User-ID", user)
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	png := []byte("\x89PNG\r\n\x1a\n fake")
	if code, out := send("bob", "robe.png", "image/png", png, "x"); code != 404 {
		t.Fatalf("another business never sends in this conversation: %d %s", code, out)
	}
	if code, out := send("alice", "robe.png", "image/png", png, "La robe en rouge"); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := send("alice", "facture.pdf", "application/pdf", []byte("%PDF-1.4 facture"), ""); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	mu.Lock()
	photo, doc := calls["sendPhoto"], calls["sendDocument"]
	mu.Unlock()
	if photo == nil || photo["caption"] != "La robe en rouge" || doc == nil {
		t.Fatalf("the photo and the file reach the customer's Telegram: %v", calls)
	}

	fetch := func(link string) (int, string) {
		u := strings.TrimPrefix(link, d.publicAPIBase())
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u, nil))
		return rec.Code, rec.Body.String()
	}
	link := photo["photo"].(string)
	if code, body := fetch(link); code != 200 || body != string(png) {
		t.Fatalf("the channel fetches the photo through its link: %d", code)
	}
	if code, _ := fetch(strings.Replace(link, "s=", "s=0", 1)); code != 404 {
		t.Fatal("a link changed by anyone else opens nothing")
	}
	if code, _ := fetch(strings.Replace(link, "m=image%2Fpng", "m=text%2Fhtml", 1)); code != 404 {
		t.Fatal("nobody can serve the file as another type")
	}

	_, out := h.do(t, "GET", "/api/customers/threads/s-tg", "alice", nil)
	var shown []string
	for _, raw := range out["messages"].([]any) {
		m := raw.(map[string]any)
		if m["role"] != "owner" {
			continue
		}
		for _, x := range m["media"].([]any) {
			shown = append(shown, x.(map[string]any)["kind"].(string))
		}
		if strings.Contains(m["text"].(string), "[") {
			t.Errorf("the note for the agent stays out of the owner's bubble: %v", m["text"])
		}
	}
	if strings.Join(shown, ",") != "photo,file" {
		t.Fatalf("the conversation shows what the owner sent: %v", out["messages"])
	}
}
