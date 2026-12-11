package identity

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func untouchedAuto(row *models.AgentIdentity) bool {
	if row == nil || !row.IsDefault || row.ArchivedAt != nil {
		return false
	}
	if row.Title != "" || strings.TrimSpace(row.Bio) != "" || strings.TrimSpace(row.Brief) != "" ||
		strings.TrimSpace(row.Mission) != "" || strings.TrimSpace(row.JobAnswers) != "" {
		return false
	}
	return row.Avatar == "" || row.Avatar == personaAvatar(row.Name, row.Handle)
}

func (s *Store) AdoptForTemplate(ctx context.Context, userID, scope string, in Input) (*models.AgentIdentity, error) {
	defer Touch(scope)
	handle := NormalizeHandle(in.Handle)
	if !ValidHandle(handle) || strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.AppID) == "" {
		return nil, ErrBadInput
	}
	if err := s.canReach(ctx, userID, scope); err != nil {
		return nil, err
	}
	var holder models.AgentIdentity
	err := s.db.WithContext(ctx).Where("owner_scope = ? AND handle = ?", scope, handle).First(&holder).Error
	switch {
	case err == nil && holder.AppID != in.AppID && untouchedAuto(&holder):
		names, nerr := s.usedNames(ctx, scope)
		if nerr != nil {
			return nil, nerr
		}
		names[strings.ToLower(strings.TrimSpace(in.Name))] = true
		name, fresh, perr := s.pickPersona(ctx, scope, holder.AppID, names)
		if perr != nil {
			return nil, perr
		}
		if uerr := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).Where("id = ?", holder.ID).
			Updates(map[string]any{"name": name, "handle": fresh, "avatar": personaAvatar(name, fresh)}).Error; uerr != nil {
			return nil, uerr
		}
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		return nil, err
	}
	var def models.AgentIdentity
	err = s.db.WithContext(ctx).Where("owner_scope = ? AND app_id = ? AND is_default = ? AND archived_at IS NULL", scope, in.AppID, true).
		Order("created_at").First(&def).Error
	if err == nil && untouchedAuto(&def) {
		if def.Handle != handle {
			if taken, terr := s.handleTaken(ctx, scope, handle); terr != nil {
				return nil, terr
			} else if taken {
				return s.Create(ctx, userID, scope, in)
			}
		}
		updates := map[string]any{
			"handle": handle, "name": strings.TrimSpace(in.Name), "title": strings.TrimSpace(in.Title),
			"avatar": strings.TrimSpace(in.Avatar), "bio": strings.TrimSpace(in.Bio),
			"agent_id": strings.TrimSpace(in.AgentID), "model": strings.TrimSpace(in.Model), "mode": strings.TrimSpace(in.Mode),
		}
		if uerr := s.db.WithContext(ctx).Model(&models.AgentIdentity{}).Where("id = ?", def.ID).Updates(updates).Error; uerr != nil {
			return nil, uerr
		}
		var out models.AgentIdentity
		if gerr := s.db.WithContext(ctx).Where("id = ?", def.ID).First(&out).Error; gerr != nil {
			return nil, gerr
		}
		return &out, nil
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	return s.Create(ctx, userID, scope, in)
}
