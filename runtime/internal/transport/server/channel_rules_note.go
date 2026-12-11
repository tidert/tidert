package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func rulesFingerprint(everyone, mine string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(everyone) + "\x00" + strings.TrimSpace(mine)))
	return hex.EncodeToString(sum[:16])
}

func rulesChangeNote(everyone, mine string) string {
	everyone, mine = strings.TrimSpace(everyone), strings.TrimSpace(mine)
	if everyone == "" && mine == "" {
		return "[The owner removed this channel's rules. Stop applying any rule you followed before.]\n\n"
	}
	var b strings.Builder
	b.WriteString("[The owner changed this channel's rules. Only these apply from now on")
	if everyone != "" {
		b.WriteString(" — for everyone: " + everyone)
	}
	if mine != "" {
		b.WriteString(" — for you only: " + mine)
	}
	b.WriteString(". Any other rule you followed before no longer applies.]\n\n")
	return b.String()
}

func (d *Daemon) channelRulesChangeNote(ctx context.Context, channelSession, handle string) string {
	if d.gdb == nil || d.appMgr == nil {
		return ""
	}
	_, chanApp, err := d.sessionOwnerApp(channelSession)
	if err != nil {
		return ""
	}
	def, err := d.appMgr.GetManifest(ctx, chanApp)
	if err != nil || def == nil || def.Channel == nil {
		return ""
	}
	everyone, mine := def.Channel.Rules, ""
	for i := range def.Channel.Members {
		if def.Channel.Members[i].Handle == handle {
			mine = def.Channel.Members[i].Rules
		}
	}
	now := rulesFingerprint(everyone, mine)
	var row models.ChannelMemberSession
	if err := d.gdb.WithContext(ctx).Where("channel_session = ? AND handle = ?", channelSession, handle).Take(&row).Error; err != nil {
		return ""
	}
	if row.RulesSeen == now {
		return ""
	}
	d.gdb.WithContext(ctx).Model(&models.ChannelMemberSession{}).
		Where("channel_session = ? AND handle = ?", channelSession, handle).
		Update("rules_seen", now)
	if row.RulesSeen == "" {
		return ""
	}
	return rulesChangeNote(everyone, mine)
}
