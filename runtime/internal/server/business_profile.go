package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/identity"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

func (d *Daemon) companyAnswer(ctx context.Context, userID, key string) string {
	var p models.CompanyProfile
	if d.gdb.WithContext(ctx).Where("owner_scope = ?", identity.UserScope(userID)).Limit(1).Find(&p).Error != nil {
		return ""
	}
	if a, ok := decodeSheet(p.Answers)[key]; ok {
		return strings.TrimSpace(fmt.Sprint(a.display()))
	}
	return ""
}

func (d *Daemon) companyNameOf(ctx context.Context, userID string) string {
	return d.companyAnswer(ctx, userID, "company_name")
}
