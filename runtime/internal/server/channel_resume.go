package server

import (
	"context"
	"sync"
	"time"

	persistdb "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/db"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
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
