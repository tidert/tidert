package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm/clause"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

// Emoji reactions: a user's reactions within one session, keyed by
// (message_id, emoji). Same ownership model as pins (api_pins.go): only the
// session's owner reads or writes them. Adding twice is idempotent;
// on=false removes the reaction.

const maxReactionRunes = 16

type reactionRequest struct {
	MessageID string `json:"message_id"`
	Emoji     string `json:"emoji"`
	On        bool   `json:"on"`
}

type reactionView struct {
	MessageID string `json:"message_id"`
	Emoji     string `json:"emoji"`
}

func (d *Daemon) postReaction(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to react to a message")
		return
	}
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	var body reactionRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "could not parse request: "+err.Error())
		return
	}
	body.Emoji = strings.TrimSpace(body.Emoji)
	if body.MessageID == "" || body.Emoji == "" || utf8.RuneCountInString(body.Emoji) > maxReactionRunes {
		writeError(w, http.StatusBadRequest, "missing_field", "message_id and a short emoji are required")
		return
	}
	db := d.DB()
	if db == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "reaction store offline")
		return
	}
	if body.On {
		row := models.MessageReaction{
			UserID: userID, SessionID: sid, MessageID: body.MessageID,
			Emoji: body.Emoji, AppID: appID, CreatedAt: time.Now(),
		}
		if err := db.WithContext(r.Context()).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "session_id"}, {Name: "message_id"}, {Name: "emoji"}},
			DoNothing: true,
		}).Create(&row).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "db", err.Error())
			return
		}
	} else {
		if err := db.WithContext(r.Context()).
			Where("user_id = ? AND session_id = ? AND message_id = ? AND emoji = ?", userID, sid, body.MessageID, body.Emoji).
			Delete(&models.MessageReaction{}).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "db", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"message_id": body.MessageID, "emoji": body.Emoji, "on": body.On})
}

func (d *Daemon) getReactions(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeJSON(w, http.StatusOK, map[string]any{"reactions": []reactionView{}})
		return
	}
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	db := d.DB()
	if db == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "reaction store offline")
		return
	}
	var rows []models.MessageReaction
	if err := db.WithContext(r.Context()).
		Where("user_id = ? AND session_id = ?", userID, sid).
		Order("created_at ASC").
		Find(&rows).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	out := make([]reactionView, 0, len(rows))
	for i := range rows {
		out = append(out, reactionView{MessageID: rows[i].MessageID, Emoji: rows[i].Emoji})
	}
	writeJSON(w, http.StatusOK, map[string]any{"reactions": out})
}
