package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm/clause"

	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
)

type userTZ struct {
	tz      string
	manual  bool
	checked time.Time
}

var userTZCache sync.Map

const userTZMissTTL = 5 * time.Minute

func (d *Daemon) cachedUserTZ(ctx context.Context, userID string) userTZ {
	if v, ok := userTZCache.Load(userID); ok {
		c := v.(userTZ)
		if c.tz != "" || time.Since(c.checked) < userTZMissTTL {
			return c
		}
	}
	c := userTZ{checked: time.Now()}
	if d.gdb != nil {
		var row models.UserPreference
		if err := d.gdb.WithContext(ctx).Where("user_id = ?", userID).Limit(1).Find(&row).Error; err == nil && row.Timezone != "" {
			if _, lerr := time.LoadLocation(row.Timezone); lerr == nil {
				c.tz, c.manual = row.Timezone, row.Manual
			}
		}
	}
	userTZCache.Store(userID, c)
	if c.tz != "" {
		userTimezones.Store(userID, c.tz)
	}
	return c
}

func (d *Daemon) storeUserTZ(ctx context.Context, userID, tz string, manual bool) error {
	userTZCache.Store(userID, userTZ{tz: tz, manual: manual, checked: time.Now()})
	if tz != "" {
		userTimezones.Store(userID, tz)
	} else {
		userTimezones.Delete(userID)
	}
	if d.gdb == nil {
		return nil
	}
	row := models.UserPreference{UserID: userID, Timezone: tz, Manual: manual, UpdatedAt: time.Now().UTC()}
	return d.gdb.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"timezone", "manual", "updated_at"}),
	}).Create(&row).Error
}

func (d *Daemon) browserTimezone(userID, tz string) {
	if userID == "" || tz == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cur := d.cachedUserTZ(ctx, userID)
	if cur.manual || cur.tz == tz {
		return
	}
	_ = d.storeUserTZ(ctx, userID, tz, false)
}

func (d *Daemon) userTimezone(ctx context.Context, userID string) string {
	if userID == "" {
		return ""
	}
	if v, ok := userTimezones.Load(userID); ok {
		return v.(string)
	}
	return d.cachedUserTZ(ctx, userID).tz
}

func (d *Daemon) ruleLocationFor(ctx context.Context, ruleTZ, ownerID string) *time.Location {
	if strings.TrimSpace(ruleTZ) != "" {
		return ruleLocation(ruleTZ)
	}
	return ruleLocation(d.userTimezone(ctx, ownerID))
}

// GET /api/me/timezone
func (d *Daemon) getMyTimezone(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in first")
		return
	}
	c := d.cachedUserTZ(r.Context(), userID)
	writeJSON(w, http.StatusOK, map[string]any{"timezone": c.tz, "manual": c.manual})
}

// PUT /api/me/timezone {timezone, manual}
func (d *Daemon) putMyTimezone(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in first")
		return
	}
	var req struct {
		Timezone string `json:"timezone"`
		Manual   bool   `json:"manual"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	tz := strings.TrimSpace(req.Timezone)
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			writeError(w, http.StatusBadRequest, "unknown_timezone", "unknown time zone: "+tz)
			return
		}
	}
	if req.Manual && tz == "" {
		writeError(w, http.StatusBadRequest, "timezone_required", "pick a time zone")
		return
	}
	if err := d.storeUserTZ(r.Context(), userID, tz, req.Manual); err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"timezone": tz, "manual": req.Manual})
}
