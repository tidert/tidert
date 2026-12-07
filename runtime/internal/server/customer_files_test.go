package server

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/blobstore"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func TestCustomerFiles_WhatTheCustomerSendsShowsInTheConversationAndOnlyPhotosReachTheAgent(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	d.blobStore = blobstore.New(t.TempDir())
	if err := d.gdb.AutoMigrate(&models.WhatsAppThread{}, &models.TelegramThread{}); err != nil {
		t.Fatal(err)
	}
	h.mux.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Get("/api/customers/threads/{session_id}", d.getCustomerThread)
		r.Get("/api/customers/threads/{session_id}/media/{hash}", d.customerThreadMedia)
	})
	for _, sid := range []string{"s-wa", "s-bob"} {
		ctxA, cancel := appendCtx(ctx)
		_, _ = d.sessionStore.AppendDurable(ctxA, sessionstore.Event{Type: sessionstore.EventSessionStarted, SessionID: sid, AppID: "chat", UserID: "alice", Meta: &sessionstore.MetaPayload{Title: sid}})
		cancel()
	}
	now := time.Now().UTC()
	d.gdb.Create(&models.WhatsAppThread{ID: "w1", LineID: "l", UserID: "alice", Customer: "2250707070707", Name: "Awa", SessionID: "s-wa", LastInbound: now, CreatedAt: now})
	d.gdb.Create(&models.WhatsAppThread{ID: "w2", LineID: "l2", UserID: "bob", Customer: "2250707070708", Name: "X", SessionID: "s-bob", LastInbound: now, CreatedAt: now})

	var pic bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	_ = png.Encode(&pic, img)
	photo := d.keepCustomerImage(ctx, pic.Bytes())
	voice := d.keptVoice(ctx, []byte("OggS fake voice"), "audio/ogg")
	file := d.keepCustomerFile(ctx, []byte("%PDF-1.4 facture"), "application/pdf", "facture.pdf")
	if photo == nil || len(voice) != 1 || file == nil {
		t.Fatal("the photo, the voice message and the file are kept")
	}
	if _, err := d.appendCustomerMessageIn(ctx, "s-wa", "chat", "alice", chanIn{}, photoText("cette robe"), []sessionstore.BlobRef{*photo}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.appendCustomerMessageIn(ctx, "s-wa", "chat", "alice", chanIn{}, voiceNotePrefix+"je la veux en rouge", voice); err != nil {
		t.Fatal(err)
	}
	if _, err := d.appendCustomerMessageIn(ctx, "s-wa", "chat", "alice", chanIn{}, "[the customer sent a document facture.pdf]", []sessionstore.BlobRef{*file}); err != nil {
		t.Fatal(err)
	}

	st, _ := d.sessionStore.State("s-wa")
	st.RLock()
	for _, m := range st.Messages {
		for _, a := range m.Attachments {
			if !strings.HasPrefix(a.Mime, "image/") {
				t.Errorf("the agent never gets audio or a file to read as such: %s", a.Mime)
			}
		}
	}
	st.RUnlock()

	code, out := h.do(t, "GET", "/api/customers/threads/s-wa", "alice", nil)
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	kinds := map[string]map[string]any{}
	for _, raw := range out["messages"].([]any) {
		m := raw.(map[string]any)
		media, _ := m["media"].([]any)
		for _, x := range media {
			it := x.(map[string]any)
			kinds[it["kind"].(string)] = it
			if m["role"] != "user" {
				t.Errorf("what the customer sent shows as their bubble, not a note: %v", m)
			}
		}
	}
	if kinds["photo"] == nil || kinds["voice"] == nil || kinds["file"] == nil || kinds["file"]["name"] != "facture.pdf" {
		t.Fatalf("the photo, the voice message and the file show in the conversation: %v", out["messages"])
	}

	get := func(user, u string) (int, string, []byte) {
		req := httptest.NewRequest(http.MethodGet, u, nil)
		req.Header.Set("X-User-Id", user)
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		body, _ := io.ReadAll(rec.Body)
		return rec.Code, rec.Header().Get("Content-Type"), body
	}
	if code, mime, body := get("alice", kinds["voice"]["url"].(string)); code != 200 || mime != "audio/ogg" || string(body) != "OggS fake voice" {
		t.Fatalf("the business plays the voice message: %d %s", code, mime)
	}
	if code, _, _ := get("bob", kinds["voice"]["url"].(string)); code != 404 {
		t.Fatal("another business never reaches it")
	}
	if code, _, _ := get("alice", "/api/customers/threads/s-wa/media/"+strings.Repeat("a", 64)); code != 404 {
		t.Fatal("only what came with this conversation is served")
	}
}
