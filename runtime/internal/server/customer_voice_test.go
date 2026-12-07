package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

func TestVoiceNotes_ACustomerVoiceMessageReachesTheAgentAsText(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var heard []string
	prev := customerTranscriber
	customerTranscriber = func(_ *Daemon, _ context.Context, userID, _ string, audio []byte, format string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		heard = append(heard, userID+":"+format+":"+string(audio))
		if string(audio) == "silence" {
			return "", errors.New("nothing heard")
		}
		return "Je veux deux cartons de lait livrés à Cocody", nil
	}
	defer func() { customerTranscriber = prev }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_path":"voice/`+b["file_id"].(string)+`.oga"}}`)
		case strings.Contains(r.URL.Path, "/file/bot"):
			if strings.Contains(r.URL.Path, "quiet") {
				_, _ = io.WriteString(w, "silence")
				return
			}
			_, _ = io.WriteString(w, "OGGDATA")
		case r.URL.Path == "/MEDIA1":
			if r.Header.Get("Authorization") != "Bearer EAAtoken" {
				w.WriteHeader(401)
				return
			}
			_, _ = io.WriteString(w, `{"url":"`+"http://"+r.Host+`/download/MEDIA1"}`)
		case r.URL.Path == "/download/MEDIA1":
			if r.Header.Get("Authorization") != "Bearer EAAtoken" {
				w.WriteHeader(401)
				return
			}
			_, _ = io.WriteString(w, "WAOGG")
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	prevTG := telegramAPIBase
	telegramAPIBase = srv.URL
	defer func() { telegramAPIBase = prevTG }()
	t.Setenv("WHATSAPP_API_BASE", srv.URL)

	got := d.telegramVoiceText(ctx, "alice", "chat", "123:tok", "loud")
	if got != "🎤 Je veux deux cartons de lait livrés à Cocody" {
		t.Fatalf("a Telegram voice message becomes the customer's words: %q", got)
	}
	if got := d.telegramVoiceText(ctx, "alice", "chat", "123:tok", "quiet"); got != voiceNoteFallback {
		t.Fatalf("when nothing is understood the agent asks the customer to write: %q", got)
	}
	got = d.whatsappVoiceText(ctx, "alice", "chat", "EAAtoken", "MEDIA1")
	if got != "🎤 Je veux deux cartons de lait livrés à Cocody" {
		t.Fatalf("a WhatsApp voice message becomes the customer's words: %q", got)
	}
	if got := d.whatsappVoiceText(ctx, "alice", "chat", "wrong", "MEDIA1"); got != voiceNoteFallback {
		t.Fatalf("a media WhatsApp refuses falls back to asking to write: %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(heard) != 3 || heard[0] != "alice:ogg:OGGDATA" || heard[2] != "alice:ogg:WAOGG" {
		t.Fatalf("the audio is downloaded and transcribed for the business that received it: %v", heard)
	}
	if !strings.Contains(customerContext("Awa", "+225"), "🎤") {
		t.Fatal("the agent is told what a 🎤 message is")
	}
}
