package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func openWatchAlerts(d *Daemon, user, kind string) int64 {
	var n int64
	d.gdb.Model(&models.OwnerAlert{}).Where("user_id = ? AND kind = ? AND done_at IS NULL", user, kind).Count(&n)
	return n
}

func TestWatchdog_ACustomerLeftWithoutAnswerIsToldToTheTeamUntilAnswered(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.Customer{}, &models.WhatsAppThread{}, &models.WhatsAppLine{}, &models.CustomerThreadControl{}, &models.OwnerAlert{}); err != nil {
		t.Fatal(err)
	}
	line := models.WhatsAppLine{ID: "watch-line", UserID: "alice", AppID: "chat", PhoneNumberID: "PW", VerifyToken: "v", Enabled: true}
	d.gdb.Create(&line)
	d.whatsappDeliver(line, "2250707070707", "Awa", chanIn{ID: "wa:W1"}, "Bonjour, c'est ouvert ?")
	var th models.WhatsAppThread
	d.gdb.Where("line_id = ?", line.ID).First(&th)
	if waiting, _ := d.customerWaiting(th.SessionID); !waiting {
		t.Fatal("the customer's last message has no answer yet")
	}

	d.watchAnswers(ctx, time.Now().Add(10*time.Minute))
	if openWatchAlerts(d, "team", alertWatchUnanswered) != 0 {
		t.Fatal("no one is told while the watch has no team")
	}
	t.Setenv("FLUXRT_WATCHDOG_USERS", "team")
	d.watchAnswers(ctx, time.Now().Add(2*time.Minute))
	if openWatchAlerts(d, "team", alertWatchUnanswered) != 0 {
		t.Fatal("two minutes of waiting is not yet a fault")
	}
	d.watchAnswers(ctx, time.Now().Add(10*time.Minute))
	d.watchAnswers(ctx, time.Now().Add(15*time.Minute))
	if n := openWatchAlerts(d, "team", alertWatchUnanswered); n != 1 {
		t.Fatalf("ten minutes without answer is told to the team, once: %d", n)
	}
	if openWatchAlerts(d, "alice", alertWatchUnanswered) != 0 {
		t.Fatal("the owner never gets the team's alert")
	}

	for _, cut := range []string{
		"[Turn stopped: no progress for the safety window — the task may be stuck. Send another message to continue.]",
		"Oui nous sommes\n\n<fluxrt-directive type=\"interrupted\" severity=\"info\">\n<task>Response interrupted before completion</task>\n</fluxrt-directive>",
	} {
		if _, err := d.sessionStore.Append(ctx, sessionstore.Event{Type: sessionstore.EventAssistantMessage, SessionID: th.SessionID, AppID: "chat", UserID: "alice",
			Message: &sessionstore.MessagePayload{Role: "assistant", Content: cut}}); err != nil {
			t.Fatal(err)
		}
		if waiting, _ := d.customerWaiting(th.SessionID); !waiting {
			t.Fatalf("a turn cut on the way is no answer: %q", cut)
		}
	}

	if _, _, err := d.appendThreadNote(ctx, "alice", th.SessionID, ownerReplyPrefix+"Oui, jusqu'à 20 h"); err != nil {
		t.Fatal(err)
	}
	if waiting, _ := d.customerWaiting(th.SessionID); waiting {
		t.Fatal("the owner answering by himself is an answer")
	}
	d.watchAnswers(ctx, time.Now().Add(20*time.Minute))
	if openWatchAlerts(d, "team", alertWatchUnanswered) != 0 {
		t.Fatal("once answered, the alert closes by itself")
	}
}

func TestWatchdog_AnAlertWhoseSubjectLeftTheWatchIsClosedSoTheNextIncidentIsTold(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.Customer{}, &models.WhatsAppThread{}, &models.WhatsAppLine{}, &models.CustomerThreadControl{}, &models.OwnerAlert{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUXRT_WATCHDOG_USERS", "team")
	line := models.WhatsAppLine{ID: "stale-line", UserID: "alice", AppID: "chat", PhoneNumberID: "PS", VerifyToken: "v", Enabled: true}
	d.gdb.Create(&line)
	d.whatsappDeliver(line, "2250707070708", "Awa", chanIn{ID: "wa:S1"}, "Bonjour ?")
	d.watchAnswers(ctx, time.Now().Add(10*time.Minute))
	if openWatchAlerts(d, "team", alertWatchUnanswered) != 1 {
		t.Fatal("the customer waiting is told")
	}
	// Hours later the customer is out of the window the watch reads: the alert does not stay open forever.
	d.watchAnswers(ctx, time.Now().Add(5*time.Hour))
	if openWatchAlerts(d, "team", alertWatchUnanswered) != 0 {
		t.Fatal("a customer no longer watched has its alert closed")
	}
}

func TestWatchdog_AnAlertTheTeamSetAsideIsNotRaisedAgainUntilTheFaultIsGone(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.WhatsAppLine{}, &models.OwnerAlert{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUXRT_WATCHDOG_USERS", "team")
	line := models.WhatsAppLine{ID: "aside-line", UserID: "alice", AppID: "chat", PhoneNumberID: "PA", VerifyToken: "v", Number: "2250202", Enabled: true, Problem: "unlinked"}
	d.gdb.Create(&line)
	d.watchChannels(ctx)
	// The team reads it in the bell and sets it aside.
	d.gdb.Model(&models.OwnerAlert{}).Where("user_id = ? AND done_at IS NULL", "team").Update("done_at", time.Now().UTC())
	for range 3 {
		d.watchChannels(ctx)
	}
	var n int64
	d.gdb.Model(&models.OwnerAlert{}).Where("user_id = ? AND kind = ?", "team", alertWatchChannel).Count(&n)
	if n != 1 || openWatchAlerts(d, "team", alertWatchChannel) != 0 {
		t.Fatalf("one alert for the fault, never again every round: %d alerts", n)
	}
	// Fixed, then down again: that is a new fault, told.
	d.gdb.Model(&models.WhatsAppLine{}).Where("id = ?", line.ID).Update("problem", "")
	d.watchChannels(ctx)
	d.gdb.Model(&models.WhatsAppLine{}).Where("id = ?", line.ID).Update("problem", "unlinked")
	d.watchChannels(ctx)
	if openWatchAlerts(d, "team", alertWatchChannel) != 1 {
		t.Fatal("the next fault of the same line is told")
	}
}

func TestWatchdog_ABackupThatStoppedSucceedingIsToldUntilItRunsAgain(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.OwnerAlert{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUXRT_WATCHDOG_USERS", "team")
	now := time.Now()
	d.watchBackup(ctx, now)
	if openWatchAlerts(d, "team", alertWatchBackup) != 0 {
		t.Fatal("nothing is watched while no backup file is named")
	}
	file := filepath.Join(t.TempDir(), "last_ok")
	t.Setenv("FLUXRT_WATCHDOG_BACKUP_FILE", file)
	d.watchBackup(ctx, now)
	if openWatchAlerts(d, "team", alertWatchBackup) != 1 {
		t.Fatal("a backup that never succeeded is told")
	}
	os.WriteFile(file, []byte(fmt.Sprintf("%d\n", now.Add(-2*time.Hour).Unix())), 0o644)
	d.watchBackup(ctx, now)
	if openWatchAlerts(d, "team", alertWatchBackup) != 0 {
		t.Fatal("last night's backup closes the alert")
	}
	d.watchBackup(ctx, now.Add(31*time.Hour))
	d.watchBackup(ctx, now.Add(32*time.Hour))
	if openWatchAlerts(d, "team", alertWatchBackup) != 1 {
		t.Fatal("a night missed is told, once")
	}
}

func TestWatchdog_AChannelWithAProblemIsToldUntilFixed(t *testing.T) {
	h := voiceHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.AutoMigrate(&models.WhatsAppLine{}, &models.OwnerAlert{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUXRT_WATCHDOG_USERS", "team")
	line := models.WhatsAppLine{ID: "watch-line-2", UserID: "alice", AppID: "chat", PhoneNumberID: "PX", VerifyToken: "v", Number: "2250101", Enabled: true, Problem: "unlinked"}
	d.gdb.Create(&line)
	d.watchChannels(ctx)
	if openWatchAlerts(d, "team", alertWatchChannel) != 1 {
		t.Fatal("a connected WhatsApp with a problem is told to the team")
	}
	d.gdb.Model(&models.WhatsAppLine{}).Where("id = ?", line.ID).Update("problem", "")
	d.watchChannels(ctx)
	if openWatchAlerts(d, "team", alertWatchChannel) != 0 {
		t.Fatal("fixed, the alert closes by itself")
	}
}
