package server

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func TestThreadOnAMemberMessage_KeepsItsSessionAndRepliesWhereItWasAsked(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newTeamsTestHarness(t)
	d := h.daemon
	ctx := context.Background()
	if err := d.gdb.Create(&models.ChannelMemberSession{
		ChannelSession: "chan-1", Handle: "dan", Principal: "alice", MemberApp: "chat", MemberSession: "dan-sess", LastPostedSeq: 0,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := d.continueMemberInThread(ctx, "chan-1", "thread-1", "dan"); err != nil {
		t.Fatal(err)
	}
	var threadRow models.ChannelMemberSession
	if err := d.gdb.First(&threadRow, "channel_session = ? AND handle = ?", "thread-1", "dan").Error; err != nil {
		t.Fatal(err)
	}
	if threadRow.MemberSession != "dan-sess" {
		t.Fatalf("the thread talks to the member's own session: %+v", threadRow)
	}
	sid, err := d.ensureChannelMemberSession(ctx, "thread-1", "dan")
	if err != nil || sid != "dan-sess" {
		t.Fatalf("delivering in the thread reaches that session: %q %v", sid, err)
	}

	older, newer := time.Now().UTC().Add(-time.Minute), time.Now().UTC()
	d.gdb.Model(&models.ChannelMemberSession{}).Where("channel_session = ?", "chan-1").Update("delivered_at", older)
	d.gdb.Model(&models.ChannelMemberSession{}).Where("channel_session = ?", "thread-1").Update("delivered_at", newer)
	var row models.ChannelMemberSession
	if err := d.latestMemberRow(ctx, "dan-sess", &row); err != nil || row.ChannelSession != "thread-1" {
		t.Fatalf("the reply goes to the conversation that spoke to the member last: %+v %v", row, err)
	}
	d.gdb.Model(&models.ChannelMemberSession{}).Where("channel_session = ?", "chan-1").Update("delivered_at", time.Now().UTC().Add(time.Minute))
	var again models.ChannelMemberSession
	if err := d.latestMemberRow(ctx, "dan-sess", &again); err != nil || again.ChannelSession != "chan-1" {
		t.Fatalf("and back to the channel when the channel speaks to it again: %+v %v", again, err)
	}
}
