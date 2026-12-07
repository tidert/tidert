package server

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

var defaultAdminOnly = []string{
	"fluxrt-sales", "fluxrt-marketing", "fluxrt-legal", "fluxrt-recruiting", "fluxrt-seo",
	"commercial", "marketing", "seo", "juriste", "recrutement",
}

func (d *Daemon) adminOnlySet() map[string]bool {
	list := defaultAdminOnly
	if d.cfg != nil && d.cfg.Apps.AdminOnly != nil {
		list = d.cfg.Apps.AdminOnly
	}
	out := make(map[string]bool, len(list))
	for _, id := range list {
		out[id] = true
	}
	return out
}

func (d *Daemon) seesEverything(ctx context.Context) bool {
	return d.cfg == nil || !d.cfg.Auth.Enabled || callerIsAdmin(ctx)
}

func (d *Daemon) userAlreadyHas(ctx context.Context, userID, appID string) bool {
	if d.gdb == nil || userID == "" {
		return false
	}
	var n int64
	d.gdb.WithContext(ctx).Model(&models.AppInstall{}).Where("user_id = ? AND app_id = ? AND status = ?", userID, appID, "active").Count(&n)
	if n > 0 {
		return true
	}
	d.gdb.WithContext(ctx).Model(&models.AgentIdentity{}).Where("owner_scope = ? AND app_id = ?", "user:"+userID, appID).Count(&n)
	return n > 0
}

func (d *Daemon) hiddenFromCaller(ctx context.Context, userID, appID string) bool {
	if !d.adminOnlySet()[appID] || d.seesEverything(ctx) {
		return false
	}
	return !d.userAlreadyHas(ctx, userID, appID)
}

func (d *Daemon) withoutHiddenAnswers(ctx context.Context, answers map[string]any) map[string]any {
	if d.seesEverything(ctx) || answers == nil {
		return answers
	}
	hidden := d.adminOnlySet()
	for k, v := range answers {
		list, ok := v.([]any)
		if !ok {
			continue
		}
		keep := []any{}
		for _, x := range list {
			if s, isStr := x.(string); !isStr || !hidden[s] {
				keep = append(keep, x)
			}
		}
		answers[k] = keep
	}
	return answers
}
