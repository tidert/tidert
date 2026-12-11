package server

import (
	"context"
	"time"

	"gorm.io/gorm/clause"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

var (
	onUserLocale     func(userID, loc string)
	lookupUserLocale func(userID string) string
)

func (d *Daemon) rememberUserLocale(userID, loc string) {
	if d.gdb == nil || userID == "" || !validLocaleTag(loc) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if d.storedUserLocale(userID) == loc {
		return
	}
	row := models.UserPreference{UserID: userID, Locale: loc, UpdatedAt: time.Now().UTC()}
	_ = d.gdb.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"locale", "updated_at"}),
	}).Create(&row).Error
}

func (d *Daemon) storedUserLocale(userID string) string {
	if d.gdb == nil || userID == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var row models.UserPreference
	if err := d.gdb.WithContext(ctx).Where("user_id = ?", userID).Limit(1).Find(&row).Error; err != nil {
		return ""
	}
	return row.Locale
}
