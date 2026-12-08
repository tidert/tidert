package server

import (
	"context"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

const maxBriefPins = 10

func channelPinsBrief(channelSession string, pins []models.MessagePin) string {
	if len(pins) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Pinned in this channel\nThe owner pinned these messages so the team keeps them in mind. Treat them as standing reference: decisions, facts and instructions that still hold. A message that is no longer listed here was unpinned and is no longer a reference.\n")
	for i := range pins {
		text := strings.Join(strings.Fields(pins[i].Text), " ")
		if text == "" {
			continue
		}
		b.WriteString("- ")
		if a := strings.TrimSpace(pins[i].Author); a != "" {
			if !strings.HasPrefix(a, "@") && !strings.ContainsAny(a, " \t") {
				a = "@" + a
			}
			b.WriteString(a + ": ")
		}
		b.WriteString(clipBrief(text, 500))
		if sid, seq, ok := strings.Cut(pins[i].MessageID, ":"); ok && sid == channelSession && seq != "" {
			b.WriteString(" [m:" + seq + "]")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (d *Daemon) channelPins(ctx context.Context, principal, channelSession string) []models.MessagePin {
	if d.gdb == nil || principal == "" || channelSession == "" {
		return nil
	}
	var rows []models.MessagePin
	if err := d.gdb.WithContext(ctx).
		Where("user_id = ? AND session_id = ?", principal, channelSession).
		Order("created_at DESC").Limit(maxBriefPins).
		Find(&rows).Error; err != nil {
		return nil
	}
	return rows
}
