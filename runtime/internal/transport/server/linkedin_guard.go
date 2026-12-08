package server

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

var linkedinDailyCaps = map[string]int{
	"linkedin.invite":       20,
	"linkedin.send_message": 50,
}

func (d *Daemon) connectorGuard(ctx context.Context, id tool.Identity, name string, args map[string]any) (string, func()) {
	if deny, release := d.mailGuard(ctx, id, name, args); deny != "" || release != nil {
		return deny, release
	}
	return d.linkedinGuard(ctx, id, name)
}

func (d *Daemon) linkedinGuard(ctx context.Context, id tool.Identity, name string) (string, func()) {
	limit, capped := linkedinDailyCaps[name]
	if !capped || d.gdb == nil || id.UserID == "" {
		return "", nil
	}
	if id.SessionID != "" {
		if identityID, rule := agentRuleOf(d, ctx, id.SessionID, "sending"); identityID != "" && rule == "draft" {
			return "Nothing was sent on LinkedIn: your owner approves every message before it goes out. Write the note or message in your report for the owner, with the profile it is for.", nil
		}
	}
	day := time.Now().UTC().Format("2006-01-02")
	var reserved bool
	_ = d.gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.OutboundActionDay{Owner: id.UserID, Action: name, Day: day}).Error; err != nil {
			return err
		}
		res := tx.Model(&models.OutboundActionDay{}).Where("owner = ? AND action = ? AND day = ? AND count < ?", id.UserID, name, day, limit).UpdateColumn("count", gorm.Expr("count + 1"))
		reserved = res.Error == nil && res.RowsAffected == 1
		return res.Error
	})
	if !reserved {
		what := "connection requests"
		if name == "linkedin.send_message" {
			what = "messages"
		}
		return fmt.Sprintf("Nothing was sent: the %d LinkedIn %s of today are used. The limit keeps the owner's account from being restricted by LinkedIn; continue tomorrow.", limit, what), nil
	}
	return "", func() {
		d.gdb.Model(&models.OutboundActionDay{}).Where("owner = ? AND action = ? AND day = ? AND count > 0", id.UserID, name, day).UpdateColumn("count", gorm.Expr("count - 1"))
	}
}
