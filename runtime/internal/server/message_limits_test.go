package server

import (
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

func TestLimits_AFloodingCustomerIsSlowedAndTheOwnerToldOnce(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.OwnerAlert{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUXRT_CUSTOMER_MESSAGES_PER_HOUR", "3")
	ok := 0
	for i := 0; i < 6; i++ {
		if d.customerMayWrite("alice", "ava", "s-flood", "whatsapp", "225070000001", "Spam") {
			ok++
		}
	}
	if ok != 3 {
		t.Fatalf("a customer gets the agent's answers up to the hourly limit, then she pauses for them: %d answered", ok)
	}
	if !d.customerMayWrite("alice", "ava", "s-other", "whatsapp", "225070000002", "Awa") {
		t.Fatal("another customer is never slowed by someone else's flood")
	}
	var n int64
	d.gdb.Model(&models.OwnerAlert{}).Where("kind = ?", alertCustomerFlood).Count(&n)
	if n != 1 {
		t.Fatalf("the owner is told once per flooding conversation: %d", n)
	}
}

func TestLimits_MessageFailuresAlertTheOwnerOncePerConversation(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	if err := d.gdb.AutoMigrate(&models.OwnerAlert{}, &models.Customer{}); err != nil {
		t.Fatal(err)
	}
	d.customerUnreachable(t.Context(), "alice", "ava", "s1")
	d.customerUnreachable(t.Context(), "alice", "ava", "s1")
	var n int64
	d.gdb.Model(&models.OwnerAlert{}).Where("kind = ?", alertMessageFailed).Count(&n)
	if n != 1 {
		t.Fatalf("a message that cannot reach a customer alerts the owner, once per conversation: %d", n)
	}
}
