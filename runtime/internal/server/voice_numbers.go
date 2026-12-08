package server

import (
	"context"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

func (d *Daemon) appPhoneNumbers(ctx context.Context, userID, appID string) []string {
	if d.gdb == nil || appID == "" {
		return nil
	}
	var lines []models.VoiceLine
	q := d.gdb.WithContext(ctx).Where("app_id = ? AND number <> ''", appID)
	if userID != "" {
		q = q.Where("user_id = ?", userID)
	}
	if q.Find(&lines).Error != nil {
		return nil
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, l.Number)
	}
	return out
}
