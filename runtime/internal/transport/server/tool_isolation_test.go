package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestIsolation_ACustomerNeverMakesTheShopWriteToSomeoneElse(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.WhatsAppThread{}, &models.WhatsAppLine{}, &models.Customer{}, &models.TelegramThread{}, &models.MetaThread{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now().UTC()
	d.gdb.Create(&models.WhatsAppThread{ID: "t1", LineID: "l1", UserID: "alice", Customer: "237698947127", SessionID: "s-awa", LastInbound: now})
	d.gdb.Create(&models.WhatsAppThread{ID: "t2", LineID: "l1", UserID: "alice", Customer: "225070000002", SessionID: "s-ben", LastInbound: now})
	b := whatsappSender{d: d}
	for name, to := range map[string]string{
		"another customer": "+225070000002",
		"a stranger":       "+33612345678",
	} {
		if _, err := b.Send(ctx, "alice", "s-awa", to, "votre commande est annulée"); err == nil || !strings.Contains(err.Error(), "only ever write to that customer") {
			t.Fatalf("a message to %s from a customer's conversation is refused: %v", name, err)
		}
	}
	if err := d.customerOnlyTo(ctx, "alice", "s-awa", "+23798947127"); err != nil {
		t.Fatalf("the customer themself is always reachable, whatever form their number takes: %v", err)
	}
	if err := d.customerOnlyTo(ctx, "alice", "s-owner", "+33612345678"); err != nil {
		t.Fatalf("the owner's own chat still writes to anyone: %v", err)
	}
}
