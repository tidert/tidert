package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestWhatsApp_AMessageCaughtByARestartStillReachesItsConversation(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.WhatsAppLine{}, &models.WhatsAppThread{}, &models.WhatsAppSeen{}, &models.WhatsAppInbox{}, &models.UserAppSecret{}); err != nil {
		t.Fatal(err)
	}
	line := models.WhatsAppLine{ID: "line1", UserID: "alice", AppID: "chat", PhoneNumberID: "PN1", Identity: "@sarah", Enabled: true, CreatedAt: time.Now()}
	if err := d.gdb.Create(&line).Error; err != nil {
		t.Fatal(err)
	}
	st := d.ensureSecretStore()
	st.set("alice", waSecretApp, waTokenKeyPrefix+line.ID, "EAAtoken")
	st.set("alice", waSecretApp, waSecretKeyPrefx+line.ID, "s3cret")
	h.mux.Post("/api/public/whatsapp/{line_id}", d.whatsappInbound)
	post := func(body string) {
		mac := hmac.New(sha256.New, []byte("s3cret"))
		mac.Write([]byte(body))
		req := httptest.NewRequest("POST", "/api/public/whatsapp/line1", strings.NewReader(body))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		h.mux.ServeHTTP(httptest.NewRecorder(), req)
	}
	userSays := func(sid, text string) int {
		st, _ := d.sessionStore.State(sid)
		if st == nil {
			return 0
		}
		st.RLock()
		defer st.RUnlock()
		n := 0
		for _, m := range st.Messages {
			if m.Role == "user" && m.Content == text {
				n++
			}
		}
		return n
	}
	threadOf := func(customer string) models.WhatsAppThread {
		var th models.WhatsAppThread
		for i := 0; i < 300; i++ {
			if d.gdb.Where("customer = ?", customer).Limit(1).Find(&th); th.ID != "" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		return th
	}

	post(`{"entry":[{"changes":[{"value":{"metadata":{"phone_number_id":"PN1"},"contacts":[{"wa_id":"2250701","profile":{"name":"Awa"}}],"messages":[{"id":"wamid.A","from":"2250701","type":"text","text":{"body":"Le pain est à combien ?"}}]}}]}]}`)
	th := threadOf("2250701")
	var kept models.WhatsAppInbox
	for i := 0; i < 300; i++ {
		if d.gdb.Where("message_id = ?", "wa:wamid.A").Limit(1).Find(&kept); kept.DoneAt != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if th.ID == "" || userSays(th.SessionID, "Le pain est à combien ?") != 1 || kept.DoneAt == nil {
		t.Fatalf("a message in its conversation is marked done in the inbox: %+v %+v", th, kept)
	}

	// A message Meta delivered, then the daemon stopped before it reached the conversation.
	raw := `{"entry":[{"changes":[{"value":{"metadata":{"phone_number_id":"PN1"},"contacts":[{"wa_id":"2250702","profile":{"name":"Koffi"}}],"messages":[{"id":"wamid.B","from":"2250702","type":"text","text":{"body":"Vous êtes ouverts dimanche ?"}}]}}]}]}`
	d.gdb.Create(&models.WhatsAppSeen{MessageID: "wamid.B", CreatedAt: time.Now()})
	d.gdb.Create(&models.WhatsAppInbox{MessageID: "wa:wamid.B", Kind: "wa", LineID: "line1", Raw: raw, CreatedAt: time.Now()})
	post(raw)
	var none models.WhatsAppThread
	d.gdb.Where("customer = ?", "2250702").Limit(1).Find(&none)
	if none.ID != "" {
		t.Fatal("Meta sending it again is still a duplicate: only the replay may handle it")
	}

	d.replayWhatsAppInbox(ctx)
	th2 := threadOf("2250702")
	for i := 0; i < 300 && (th2.ID == "" || userSays(th2.SessionID, "Vous êtes ouverts dimanche ?") == 0); i++ {
		time.Sleep(10 * time.Millisecond)
		th2 = threadOf("2250702")
	}
	if th2.ID == "" || th2.Name != "Koffi" || userSays(th2.SessionID, "Vous êtes ouverts dimanche ?") != 1 {
		t.Fatalf("after the restart, the message reaches the customer's conversation, once: %+v", th2)
	}
	if !d.lastMessageUnanswered(th2.SessionID) {
		t.Fatal("the conversation now waits for the agent")
	}
	d.replayWhatsAppInbox(ctx)
	time.Sleep(50 * time.Millisecond)
	if userSays(th2.SessionID, "Vous êtes ouverts dimanche ?") != 1 {
		t.Fatal("a second boot never replays it again")
	}
	if got := d.waitingCustomers(ctx, time.Now().UTC().Add(-time.Hour)); len(got) != 2 {
		t.Fatalf("both customers of the line are found when the daemon looks for who still waits: %+v", got)
	}
}
