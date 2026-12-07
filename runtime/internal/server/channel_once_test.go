package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func TestInboundOnce_ACopyIsRefusedADifferentMessageNever(t *testing.T) {
	o := newInboundOnce(time.Minute, 100)
	now := time.Now()
	if !o.claim("l|c|A", now) || o.claim("l|c|A", now.Add(5*time.Second)) {
		t.Fatal("the second copy of A is refused")
	}
	if !o.claim("l|c|B", now) {
		t.Fatal("another message, even with the same words, is taken")
	}
	o.release("l|c|C")
	if !o.claim("l|c|C", now) {
		t.Fatal("a message never claimed is taken")
	}
	o.release("l|c|C")
	if !o.claim("l|c|C", now.Add(time.Second)) {
		t.Fatal("a message released because it never reached its conversation is taken again")
	}
	if !o.claim("l|c|A", now.Add(2*time.Minute)) {
		t.Fatal("an id is forgotten after its while")
	}
}

func TestInboundOnce_MemoryStaysFlat(t *testing.T) {
	o := newInboundOnce(time.Hour, 1000)
	now := time.Now()
	for i := 0; i < 200_000; i++ {
		o.claim(fmt.Sprintf("l|c|%d", i), now.Add(time.Duration(i)*time.Millisecond))
	}
	seen, queued := o.size()
	if seen > 1000 || queued > 1000 || cap(o.queue) > 4096 {
		t.Fatalf("past the cap the oldest go: seen %d, queued %d, capacity %d", seen, queued, cap(o.queue))
	}
	if !o.claim("l|c|5", now.Add(time.Hour)) || o.claim("l|c|199999", now.Add(200*time.Second)) {
		t.Fatal("the oldest were forgotten, the latest kept")
	}
}

func TestWhatsAppDeliver_TheSameMessageTwiceEntersOnce(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.Customer{}, &models.WhatsAppThread{}, &models.WhatsAppLine{}, &models.CustomerThreadControl{}); err != nil {
		t.Fatal(err)
	}
	line := models.WhatsAppLine{ID: "once-line", UserID: "alice", AppID: "chat", PhoneNumberID: "P1", VerifyToken: "v", Enabled: true}
	d.gdb.Create(&line)
	d.whatsappDeliver(line, "2250707070707", "Awa", chanIn{ID: "wa:3ACC1"}, "Bonjour")
	d.whatsappDeliver(line, "2250707070707", "Awa", chanIn{ID: "wa:3ACC1"}, "Bonjour")
	d.whatsappDeliver(line, "2250707070707", "Awa", chanIn{ID: "wa:3ACC2"}, "Bonjour")
	var th models.WhatsAppThread
	d.gdb.Where("line_id = ?", line.ID).First(&th)
	st, _ := d.sessionStore.State(th.SessionID)
	st.RLock()
	n := 0
	for _, m := range st.Messages {
		if m.Role == "user" && m.Content == "Bonjour" {
			n++
		}
	}
	st.RUnlock()
	if n != 2 {
		t.Fatalf("a copy enters once, a new « Bonjour » enters: %d", n)
	}
}

func TestWhatsAppDeliver_ACustomerOnANewLineNeverGetsTheConversationsOldReplies(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.Customer{}, &models.WhatsAppThread{}, &models.WhatsAppLine{}, &models.CustomerThreadControl{}); err != nil {
		t.Fatal(err)
	}
	first := models.WhatsAppLine{ID: "old-line", UserID: "alice", AppID: "chat", PhoneNumberID: "PO", VerifyToken: "v", Enabled: true}
	d.gdb.Create(&first)
	d.whatsappDeliver(first, "33767385983", "Mouchard", chanIn{ID: "wa:O1"}, "Vous avez le pagne bleu ?")
	var old models.WhatsAppThread
	d.gdb.Where("line_id = ?", first.ID).First(&old)
	if _, err := d.sessionStore.Append(ctx, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: old.SessionID, AppID: "chat", UserID: "alice",
		Message: &sessionstore.MessagePayload{Role: "assistant", Content: "Oui, 1 000 F la pièce, voici tout le stock…"}}); err != nil {
		t.Fatal(err)
	}

	// The same customer writes on another line of the business: the same conversation goes on there.
	second := models.WhatsAppLine{ID: "new-line", UserID: "alice", AppID: "chat", PhoneNumberID: "PN", VerifyToken: "v", Enabled: true}
	d.gdb.Create(&second)
	d.whatsappDeliver(second, "33767385983", "Mouchard", chanIn{ID: "wa:N1"}, "Bonjour")
	var th models.WhatsAppThread
	d.gdb.Where("line_id = ?", second.ID).First(&th)
	if texts, _ := d.assistantTextsSince(th.SessionID, th.SentUpTo); len(texts) != 0 {
		t.Fatalf("the old replies are never sent again on the new line: %q", texts)
	}
}
