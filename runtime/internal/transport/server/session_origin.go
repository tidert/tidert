package server

import (
	"context"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

const sessionOriginChannel = "channel"

func (d *Daemon) markSessionOrigins(ctx context.Context, in []sessionSummary) {
	if d.gdb == nil || len(in) == 0 {
		return
	}
	ids := make([]string, 0, len(in))
	for _, s := range in {
		ids = append(ids, s.SessionID)
	}
	origin := map[string]string{}
	if f := sessionLabels.Origins; f != nil {
		for sid, o := range f(d, ctx, ids) {
			origin[sid] = o
		}
	}
	var members []string
	if err := d.gdb.WithContext(ctx).Model(&models.ChannelMemberSession{}).
		Where("member_session IN ?", ids).Pluck("member_session", &members).Error; err == nil {
		for _, sid := range members {
			origin[sid] = sessionOriginChannel
		}
	}
	for i := range in {
		in[i].Origin = origin[in[i].SessionID]
	}
}

func onlyDirectSessions(in []sessionSummary) []sessionSummary {
	out := in[:0]
	for _, s := range in {
		if s.Origin == "" {
			out = append(out, s)
		}
	}
	return out
}
