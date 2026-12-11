package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

type modelDefault struct {
	Model            string `json:"model"`
	MaxContextTokens int    `json:"max_ctx_tokens,omitempty"`
	MaxOutputTokens  int    `json:"max_output_tokens,omitempty"`
}

type modelDefaultsStore struct {
	mu    sync.RWMutex
	cache map[string]map[string]modelDefault
	db    *gorm.DB
}

func newModelDefaultsStore(db *gorm.DB) *modelDefaultsStore {
	return &modelDefaultsStore{cache: map[string]map[string]modelDefault{}, db: db}
}

func (s *modelDefaultsStore) key(userID, appID string) string { return userID + "|" + appID }

func (s *modelDefaultsStore) get(userID, appID string) map[string]modelDefault {
	if s == nil {
		return nil
	}
	k := s.key(userID, appID)
	s.mu.RLock()
	if m, ok := s.cache[k]; ok {
		s.mu.RUnlock()
		return m
	}
	s.mu.RUnlock()

	out := map[string]modelDefault{}
	if s.db != nil {
		var rows []models.UserAppModelDefault
		if err := s.db.Where("user_id = ? AND app_id = ?", userID, appID).Find(&rows).Error; err == nil {
			for _, r := range rows {
				out[r.AgentID] = modelDefault{Model: r.Model, MaxContextTokens: r.MaxContextTokens, MaxOutputTokens: r.MaxOutputTokens}
			}
		}
	}
	s.mu.Lock()
	s.cache[k] = out
	s.mu.Unlock()
	return out
}

func (s *modelDefaultsStore) set(userID, appID string, defs map[string]modelDefault) error {
	if s == nil {
		return nil
	}
	clean := map[string]modelDefault{}
	for agentID, d := range defs {
		agentID = strings.TrimSpace(agentID)
		d.Model = strings.TrimSpace(d.Model)
		if agentID == "" || d.Model == "" {
			continue
		}
		clean[agentID] = d
	}
	if s.db != nil {
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("user_id = ? AND app_id = ?", userID, appID).
				Delete(&models.UserAppModelDefault{}).Error; err != nil {
				return err
			}
			now := time.Now().UTC()
			for agentID, d := range clean {
				row := models.UserAppModelDefault{
					UserID: userID, AppID: appID, AgentID: agentID,
					Model: d.Model, MaxContextTokens: d.MaxContextTokens, MaxOutputTokens: d.MaxOutputTokens,
					UpdatedAt: now,
				}
				if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.cache[s.key(userID, appID)] = clean
	s.mu.Unlock()
	return nil
}

func (d *Daemon) getModelDefaults(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	defs := d.modelDefaults.get(userIDOf(r.Context()), appID)
	writeJSON(w, http.StatusOK, map[string]any{"defaults": defs, "count": len(defs)})
}

func (d *Daemon) putModelDefaults(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "app_id")
	var req struct {
		Defaults map[string]modelDefault `json:"defaults"`
	}
	if err := readJSONLenient(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	uid := userIDOf(r.Context())
	if err := d.modelDefaults.set(uid, appID, req.Defaults); err != nil {
		writeError(w, http.StatusInternalServerError, "save_failed", err.Error())
		return
	}
	defs := d.modelDefaults.get(uid, appID)
	writeJSON(w, http.StatusOK, map[string]any{"defaults": defs, "count": len(defs)})
}

func (d *Daemon) directVaultProvider(ctx context.Context, userID, model string) string {
	if d.creds == nil || model == "" {
		return ""
	}
	for _, m := range d.creds.ListUserModels(ctx, userID) {
		if m.ID == model && m.Direct {
			return m.OwnedBy
		}
	}
	return ""
}

func (d *Daemon) applyModelDefaults(ctx context.Context, userID, appID, sid, skipAgent, bearer string) {
	defs := d.modelDefaults.get(userID, appID)
	if len(defs) == 0 {
		return
	}
	for agentID, def := range defs {
		if agentID == skipAgent || def.Model == "" {
			continue
		}
		meta := &sessionstore.MetaPayload{
			Model:            def.Model,
			AgentID:          agentID,
			Provider:         d.directVaultProvider(ctx, userID, def.Model),
			MaxContextTokens: def.MaxContextTokens,
			MaxOutputTokens:  def.MaxOutputTokens,
		}
		if meta.MaxContextTokens <= 0 {
			meta.MaxContextTokens = d.resolveModelWindow(ctx, bearer, def.Model, 0)
		}
		if meta.MaxOutputTokens <= 0 {
			meta.MaxOutputTokens = d.resolveModelMaxOutput(ctx, bearer, def.Model)
		}
		if _, err := d.sessionStore.AppendDurable(ctx, sessionstore.Event{
			Type:      sessionstore.EventModelChanged,
			SessionID: sid,
			AppID:     appID,
			UserID:    userID,
			Meta:      meta,
		}); err != nil {
			d.logger.Warn("createSession: model default failed", "sid", sid, "agent", agentID, "err", err.Error())
		}
	}
}
