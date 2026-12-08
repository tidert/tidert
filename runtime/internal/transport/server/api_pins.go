package server

import (
	"encoding/json"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm/clause"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/persistence/models"
)

// Pinned messages: a user's pins within one session, keyed by message_id.
// Same ownership model as feedback (api_feedback.go): only the session's
// owner reads or writes its pins. Pinning twice is idempotent; pinned=false
// removes the row.

const maxPinTextRunes = 2000

type pinRequest struct {
	MessageID string `json:"message_id"`
	Pinned    bool   `json:"pinned"`
	Text      string `json:"text"`
	Author    string `json:"author"`
	MessageTs string `json:"message_ts"`
}

type pinView struct {
	MessageID string `json:"message_id"`
	Text      string `json:"text"`
	Author    string `json:"author"`
	MessageTs string `json:"message_ts"`
	PinnedAt  string `json:"pinned_at"`
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

// postPin pins (pinned=true) or unpins (pinned=false) one message.
func (d *Daemon) postPin(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to pin a message")
		return
	}
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	var body pinRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "could not parse request: "+err.Error())
		return
	}
	if body.MessageID == "" {
		writeError(w, http.StatusBadRequest, "missing_field", "message_id is required")
		return
	}
	db := d.DB()
	if db == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "pin store offline")
		return
	}

	if body.Pinned {
		pin := models.MessagePin{
			UserID:    userID,
			SessionID: sid,
			MessageID: body.MessageID,
			AppID:     appID,
			Author:    truncateRunes(body.Author, 128),
			Text:      truncateRunes(body.Text, maxPinTextRunes),
			MessageTs: truncateRunes(body.MessageTs, 64),
			CreatedAt: time.Now(),
		}
		if err := db.WithContext(r.Context()).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "session_id"}, {Name: "message_id"}},
			DoNothing: true,
		}).Create(&pin).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "db", err.Error())
			return
		}
	} else {
		if err := db.WithContext(r.Context()).
			Where("user_id = ? AND session_id = ? AND message_id = ?", userID, sid, body.MessageID).
			Delete(&models.MessagePin{}).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "db", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"message_id": body.MessageID, "pinned": body.Pinned})
}

// getPins lists the caller's pins for the session, newest pin first.
func (d *Daemon) getPins(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeJSON(w, http.StatusOK, map[string]any{"pins": []pinView{}})
		return
	}
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	db := d.DB()
	if db == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "pin store offline")
		return
	}
	var rows []models.MessagePin
	if err := db.WithContext(r.Context()).
		Where("user_id = ? AND session_id = ?", userID, sid).
		Order("created_at DESC").
		Find(&rows).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	out := make([]pinView, 0, len(rows))
	for i := range rows {
		out = append(out, pinView{
			MessageID: rows[i].MessageID,
			Text:      rows[i].Text,
			Author:    rows[i].Author,
			MessageTs: rows[i].MessageTs,
			PinnedAt:  rows[i].CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"pins": out})
}
