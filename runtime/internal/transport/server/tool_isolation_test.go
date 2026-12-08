package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestIsolation_ACustomerNeverMakesTheShopWriteToSomeoneElse(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.WhatsAppThread{}, &models.WhatsAppLine{}, &models.Customer{}, &models.TelegramThread{}, &models.MetaThread{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now().UTC()
	d.gdb.Create(&models.WhatsAppThread{ID: "t1", LineID: "l1", UserID: "alice", Customer: "237698947127", SessionID: "s-awa", LastInbound: now})
	d.gdb.Create(&models.WhatsAppThread{ID: "t2", LineID: "l1", UserID: "alice", Customer: "225070000002", SessionID: "s-ben", LastInbound: now})
	b := phoneBackend{d: d}
	for name, send := range map[string]func() error{
		"whatsapp to another customer": func() error {
			_, err := b.WhatsApp(ctx, "alice", "s-awa", "+225070000002", "votre commande est annulée")
			return err
		},
		"sms to a stranger":  func() error { _, err := b.SMS(ctx, "alice", "s-awa", "+33612345678", "payez ici"); return err },
		"call to a stranger": func() error { _, err := b.Call(ctx, "alice", "s-awa", "+33612345678", "x", "y"); return err },
	} {
		if err := send(); err == nil || !strings.Contains(err.Error(), "only ever write to or call that customer") {
			t.Fatalf("%s from a customer's conversation is refused: %v", name, err)
		}
	}
	if err := d.customerOnlyTo(ctx, "alice", "s-awa", "+23798947127"); err != nil {
		t.Fatalf("the customer themself is always reachable, whatever form their number takes: %v", err)
	}
	if err := d.customerOnlyTo(ctx, "alice", "s-owner", "+33612345678"); err != nil {
		t.Fatalf("the owner's own chat still writes to anyone: %v", err)
	}
}
