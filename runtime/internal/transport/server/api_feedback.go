package server

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm/clause"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

// Message feedback: a user's 👍/👎 on a single assistant response, keyed by the
// response's message_id within a session. One row per (user, session, message);
// re-rating upserts, rating "none" (or "") deletes the row (un-rate). AppID is
// stored so per-agent feedback aggregates cheaply.

type feedbackRequest struct {
	MessageID string `json:"message_id"`
	Rating    string `json:"rating"` // "up" | "down" | "none"
}

// postFeedback upserts (or clears) the caller's rating for one response.
func (d *Daemon) postFeedback(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	appID := chi.URLParam(r, "app_id")
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to rate a response")
		return
	}
	// Ownership: only the session's owner may rate its responses.
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	var body feedbackRequest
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
		writeError(w, http.StatusServiceUnavailable, "unavailable", "feedback store offline")
		return
	}

	switch body.Rating {
	case "up", "down":
		fb := models.MessageFeedback{
			UserID:    userID,
			SessionID: sid,
			MessageID: body.MessageID,
			AppID:     appID,
			Rating:    body.Rating,
			UpdatedAt: time.Now(),
		}
		// Upsert on the (user, session, message) unique index.
		if err := db.WithContext(r.Context()).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "session_id"}, {Name: "message_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"rating", "app_id", "updated_at"}),
		}).Create(&fb).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "db", err.Error())
			return
		}
	case "none", "":
		if err := db.WithContext(r.Context()).
			Where("user_id = ? AND session_id = ? AND message_id = ?", userID, sid, body.MessageID).
			Delete(&models.MessageFeedback{}).Error; err != nil {
			writeError(w, http.StatusInternalServerError, "db", err.Error())
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "invalid_rating", "rating must be up, down or none")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"message_id": body.MessageID,
		"rating":     body.Rating,
	})
}

// getFeedback returns the caller's ratings for the session as a
// { message_id: "up"|"down" } map, so the UI can restore the highlighted state.
func (d *Daemon) getFeedback(w http.ResponseWriter, r *http.Request) {
	sid := sessionIDParam(r)
	userID := userIDOf(r.Context())
	if userID == "" || userID == "anonymous" {
		writeJSON(w, http.StatusOK, map[string]any{"feedback": map[string]string{}})
		return
	}
	if _, err := d.requireOwnedSession(r.Context(), sid); err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	db := d.DB()
	if db == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "feedback store offline")
		return
	}
	var rows []models.MessageFeedback
	if err := db.WithContext(r.Context()).
		Where("user_id = ? AND session_id = ?", userID, sid).
		Find(&rows).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "db", err.Error())
		return
	}
	out := make(map[string]string, len(rows))
	for i := range rows {
		out[rows[i].MessageID] = rows[i].Rating
	}
	writeJSON(w, http.StatusOK, map[string]any{"feedback": out})
}
