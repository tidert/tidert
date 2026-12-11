package server

import (
	"context"
	"testing"
	"time"
)

func TestSweepLease_OneMachineAtATimeAndAnotherTakesOver(t *testing.T) {
	h := sarahHarness(t)
	d := h.daemon
	ctx := context.Background()
	me := instanceID
	t.Cleanup(func() { instanceID = me })

	if !d.leads(ctx, "payment-reminders", time.Minute) {
		t.Fatal("the first machine takes the sweep")
	}
	if !d.leads(ctx, "payment-reminders", time.Minute) {
		t.Fatal("and keeps it at its next turn")
	}

	instanceID = "machine-b"
	if d.leads(ctx, "payment-reminders", time.Minute) {
		t.Fatal("a second machine never runs a sweep another holds: no reminder is sent twice")
	}
	if !d.leads(ctx, "opening-emails", time.Minute) {
		t.Fatal("each sweep has its own lease")
	}

	// The first machine stops: once its lease runs out, the second takes the sweep over.
	d.gdb.Model(&sweepLease{}).Where("name = ?", "payment-reminders").Update("until", time.Now().UTC().Add(-time.Second))
	if !d.leads(ctx, "payment-reminders", time.Minute) {
		t.Fatal("a sweep whose machine stopped is taken over")
	}
	instanceID = me
	if d.leads(ctx, "payment-reminders", time.Minute) {
		t.Fatal("and the first machine, back, does not run it alongside")
	}
}
