package server

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/tidert/tidert/runtime/internal/domain/tool"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

var mailSendActions = map[string]bool{
	"gmail.send_message":   true,
	"gmail.forward":        true,
	"gmail.reply":          true,
	"outlook_mail.send":    true,
	"outlook_mail.forward": true,
	"outlook_mail.reply":   true,
}

func sendsMail(name string, args map[string]any) bool {
	if !mailSendActions[name] {
		return false
	}
	if strings.HasSuffix(name, ".reply") {
		if v, ok := args["draft"].(bool); ok && v {
			return false
		}
	}
	return true
}

var agentRuleOf = (*Daemon).agentRule

func (d *Daemon) agentRule(ctx context.Context, sessionID, key string) (string, string) {
	id, _ := d.sessionAgent(ctx, sessionID)
	if id == nil {
		return "", ""
	}
	if a, ok := decodeSheet(id.JobAnswers)[key]; ok && a.Value != nil {
		if v := strings.TrimSpace(fmt.Sprint(a.Value)); v != "" {
			return id.ID, v
		}
	}
	if d.appMgr != nil {
		if def, err := d.appMgr.GetManifest(ctx, id.AppID); err == nil && def != nil && def.App.Identity != nil {
			for _, q := range def.App.Identity.JobSheet {
				if q.ID == key && q.Default != nil {
					return id.ID, strings.TrimSpace(fmt.Sprint(q.Default))
				}
			}
		}
	}
	return id.ID, ""
}

func (d *Daemon) mailGuard(ctx context.Context, id tool.Identity, name string, args map[string]any) (string, func()) {
	if d.gdb == nil || id.SessionID == "" || !sendsMail(name, args) {
		return "", nil
	}
	provider, _, _ := strings.Cut(name, ".")
	if identityID, rule := agentRuleOf(d, ctx, id.SessionID, "sending"); identityID != "" && rule == "draft" {
		return fmt.Sprintf("Nothing was sent: your owner chose that e-mails are prepared as drafts and sent only after their approval. Save it as a draft instead (%s.create_draft, or %s.reply with draft=true) and tell the owner it is ready.", provider, provider), nil
	}
	identityID, raw := agentRuleOf(d, ctx, id.SessionID, "daily_limit")
	limit, err := strconv.Atoi(raw)
	if identityID == "" || err != nil || limit <= 0 {
		return "", nil
	}
	day := time.Now().UTC().Format("2006-01-02")
	var reserved bool
	_ = d.gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.OutboundMailDay{IdentityID: identityID, Day: day}).Error; err != nil {
			return err
		}
		res := tx.Model(&models.OutboundMailDay{}).Where("identity_id = ? AND day = ? AND count < ?", identityID, day, limit).UpdateColumn("count", gorm.Expr("count + 1"))
		reserved = res.Error == nil && res.RowsAffected == 1
		return res.Error
	})
	if !reserved {
		return fmt.Sprintf("Nothing was sent: the daily limit of %d e-mails your owner set is reached, it protects their mailbox from spam folders. Save this one as a draft (%s.create_draft) and send the rest tomorrow.", limit, provider), nil
	}
	return "", func() {
		d.gdb.Model(&models.OutboundMailDay{}).Where("identity_id = ? AND day = ? AND count > 0", identityID, day).UpdateColumn("count", gorm.Expr("count - 1"))
	}
}
