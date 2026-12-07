package server

import (
	"context"
	"log/slog"
	"sync"
	"time"

	persistdb "github.com/fluxrt/fluxrt/runtime/internal/persistence/db"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

const (
	channelResumeWindow = 24 * time.Hour
	channelResumeNote   = "The runtime restarted while you were answering in this channel, and your work was interrupted. Pick up where you left off and answer the last message you received here."
)

var interruptedChannelMembers sync.Map

func (d *Daemon) channelMemberDone(ctx context.Context, memberSession string) {
	if d.gdb == nil || memberSession == "" || persistdb.Absent(d.gdb, "channel_member_sessions", "member_session", memberSession) {
		return
	}
	d.gdb.WithContext(ctx).Model(&models.ChannelMemberSession{}).
		Where("member_session = ? AND awaiting_since IS NOT NULL", memberSession).
		Update("awaiting_since", nil)
}

func (d *Daemon) markInterruptedChannelMembers(ctx context.Context) {
	if d.gdb == nil {
		return
	}
	var rows []models.ChannelMemberSession
	if err := d.gdb.WithContext(ctx).Where("awaiting_since IS NOT NULL").Limit(500).Find(&rows).Error; err != nil {
		return
	}
	for i := range rows {
		interruptedChannelMembers.Store(rows[i].MemberSession, rows[i])
	}
}

func (d *Daemon) resumeInterruptedChannelMembers(ctx context.Context) {
	interruptedChannelMembers.Range(func(k, v any) bool {
		sid, row := k.(string), v.(models.ChannelMemberSession)
		if d.sessionRunner != nil && d.sessionRunner.IsRunning(sid) {
			interruptedChannelMembers.Delete(sid)
			return true
		}
		var fresh models.ChannelMemberSession
		if err := d.gdb.WithContext(ctx).First(&fresh, "channel_session = ? AND handle = ?", row.ChannelSession, row.Handle).Error; err != nil || fresh.AwaitingSince == nil {
			interruptedChannelMembers.Delete(sid)
			return true
		}
		row = fresh
		if time.Since(*row.AwaitingSince) > channelResumeWindow {
			interruptedChannelMembers.Delete(sid)
			d.channelMemberDone(ctx, sid)
			return true
		}
		if !d.canRunInBackground(ctx, row.Principal) {
			return true
		}
		interruptedChannelMembers.Delete(sid)
		hops := row.PendingHops
		if hops < 1 {
			hops = 1
		}
		if err := d.channelDeliverToMember(ctx, row.ChannelSession, row.Handle, channelResumeNote, "", hops, ""); err != nil {
			if d.logger != nil {
				d.logger.Warn("channel member resume failed", slog.String("handle", row.Handle), slog.String("err", err.Error()))
			}
			return true
		}
		if d.logger != nil {
			d.logger.Info("channel member resumed after restart", slog.String("handle", row.Handle), slog.String("session", sid))
		}
		return true
	})
}
