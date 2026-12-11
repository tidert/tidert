package server

import (
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestChannels_TheWorkspaceListsLeaveOutTheBusinessesLines(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.WhatsAppLine{}, &models.TelegramLine{}, &models.MetaPage{}); err != nil {
		t.Fatal(err)
	}
	h.mux.Group(func(r chi.Router) {
		r.Use(aliceIsAdmin)
		r.Use(authMiddleware)
		r.Get("/api/whatsapp/lines", d.listWhatsAppLines)
		r.Get("/api/telegram/lines", d.listTelegramLines)
		r.Get("/api/meta/pages", d.listMetaPages)
	})
	now := time.Now()
	d.gdb.Create(&models.WhatsAppLine{ID: "wa-main", UserID: "alice", AppID: "ava", PhoneNumberID: "PN-MAIN", VerifyToken: "v", Enabled: true, CreatedAt: now})
	d.gdb.Create(&models.WhatsAppLine{ID: "wa-agent", UserID: "alice", AppID: "chat", PhoneNumberID: "PN-AGENT", VerifyToken: "v", Enabled: true, CreatedAt: now})
	d.gdb.Create(&models.TelegramLine{ID: "tg-main", UserID: "alice", AppID: "ava", Username: "main_bot", Enabled: true, CreatedAt: now})
	d.gdb.Create(&models.TelegramLine{ID: "tg-agent", UserID: "alice", AppID: "chat", Username: "agent_bot", Enabled: true, CreatedAt: now})
	d.gdb.Create(&models.MetaPage{ID: "mp-main", UserID: "alice", AppID: "ava", PageName: "Main page", Enabled: true, CreatedAt: now})

	for _, path := range []string{"/api/whatsapp/lines", "/api/telegram/lines", "/api/meta/pages"} {
		_, all := h.do(t, "GET", path, "alice", nil)
		if s := fmtAny(all); !strings.Contains(s, "PN-MAIN") && !strings.Contains(s, "main_bot") && !strings.Contains(s, "Main page") && !strings.Contains(s, "mp-main") {
			t.Fatalf("%s: inside the business its lines are listed: %s", path, s)
		}
		_, ws := h.do(t, "GET", path+"?exclude_app=ava", "alice", nil)
		if s := fmtAny(ws); strings.Contains(s, "PN-MAIN") || strings.Contains(s, "main_bot") || strings.Contains(s, "Main page") {
			t.Fatalf("%s: the business's lines never reach the workspace: %s", path, s)
		}
	}
	_, tg := h.do(t, "GET", "/api/telegram/lines?exclude_app=ava", "alice", nil)
	if !strings.Contains(fmtAny(tg), "agent_bot") {
		t.Fatalf("the workspace's own lines stay: %v", tg)
	}
}
