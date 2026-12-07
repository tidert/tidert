package server

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

type membershipChange struct {
	Handle string `json:"handle"`
	Name   string `json:"name,omitempty"`
}

func channelHandles(def *schema.AppDefinition) []string {
	if def == nil || def.Channel == nil {
		return nil
	}
	out := make([]string, 0, len(def.Channel.Members))
	for _, m := range def.Channel.Members {
		out = append(out, m.Handle)
	}
	return out
}

func membershipDiff(before, after []string) (added, removed []string) {
	was := map[string]bool{}
	for _, h := range before {
		was[h] = true
	}
	now := map[string]bool{}
	for _, h := range after {
		now[h] = true
		if !was[h] {
			added = append(added, h)
		}
	}
	for _, h := range before {
		if !now[h] {
			removed = append(removed, h)
		}
	}
	return added, removed
}

func membershipNote(added, removed []membershipChange) string {
	label := func(c membershipChange) string {
		if c.Name != "" {
			return c.Name + " (@" + c.Handle + ")"
		}
		return "@" + c.Handle
	}
	var parts []string
	for _, c := range added {
		parts = append(parts, label(c)+" joined the channel.")
	}
	for _, c := range removed {
		parts = append(parts, label(c)+" left the channel.")
	}
	return strings.Join(parts, " ")
}

func (d *Daemon) announceChannelMembership(appID, owner string, before, after *schema.AppDefinition) {
	added, removed := membershipDiff(channelHandles(before), channelHandles(after))
	if len(added) == 0 && len(removed) == 0 {
		return
	}
	sid := d.channelMainSession(appID, owner)
	if sid == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	now, was := d.channelTeam(ctx, owner, after), d.channelTeam(ctx, owner, before)
	var in, out []membershipChange
	for _, h := range added {
		in = append(in, membershipChange{Handle: now[h].at(h), Name: now[h].Name})
	}
	for _, h := range removed {
		out = append(out, membershipChange{Handle: was[h].at(h), Name: was[h].Name})
	}
	ctxA, cancelA := appendCtx(ctx)
	defer cancelA()
	if _, err := d.sessionStore.AppendDurable(ctxA, sessionstore.Event{
		Type: sessionstore.EventSystemMessage, SessionID: sid, AppID: appID, UserID: owner,
		Message: &sessionstore.MessagePayload{
			Role: "system", Content: membershipNote(in, out),
			Extra: map[string]any{"source": "channel_membership", "added": in, "removed": out},
		},
	}); err != nil && d.logger != nil {
		d.logger.Warn("channel: announcing a membership change failed", slog.String("channel", appID), slog.String("err", fmt.Sprint(err)))
	}
}
