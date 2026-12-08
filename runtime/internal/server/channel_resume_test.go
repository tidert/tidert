package server

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func awaiting(t *testing.T, d *Daemon, handle, sid string, since time.Time) {
	t.Helper()
	if err := d.gdb.Create(&models.ChannelMemberSession{
		ChannelSession: "chan-sess", Handle: handle, Principal: "alice", MemberApp: "fluxrt-code",
		MemberSession: sid, AwaitingSince: &since, CreatedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
}

func awaitingSince(t *testing.T, d *Daemon, handle string) *time.Time {
	t.Helper()
	var row models.ChannelMemberSession
	if err := d.gdb.First(&row, "channel_session = ? AND handle = ?", "chan-sess", handle).Error; err != nil {
		t.Fatal(err)
	}
	return row.AwaitingSince
}

func TestChannelResume_AFinishedTurnIsNoLongerAwaited(t *testing.T) {
	d := newChannelConnectorDaemon(t, nil)
	awaiting(t, d, "nina", "nina-sess", time.Now().Add(-time.Minute))

	d.channelMemberDone(context.Background(), "nina-sess")

	if awaitingSince(t, d, "nina") != nil {
		t.Fatal("a member whose turn ended is not waiting for anything")
	}
}
