package identity

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func (s *Store) CompanyAnswers(ctx context.Context, userID, scope string) (string, error) {
	if err := s.canReach(ctx, userID, scope); err != nil {
		return "", err
	}
	return s.companyAnswers(ctx, scope)
}

func (s *Store) companyAnswers(ctx context.Context, scope string) (string, error) {
	var row models.CompanyProfile
	err := s.db.WithContext(ctx).Where("owner_scope = ?", scope).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return row.Answers, err
}

func (s *Store) CompanyAnswersOfIdentity(ctx context.Context, row *models.AgentIdentity) (string, error) {
	return s.companyAnswers(ctx, row.OwnerScope)
}

func (s *Store) SetCompanyAnswers(ctx context.Context, userID, scope, answers string) error {
	defer Touch(scope)
	if err := s.canReach(ctx, userID, scope); err != nil {
		return err
	}
	row := models.CompanyProfile{OwnerScope: scope, Answers: answers, UpdatedBy: userID, UpdatedAt: time.Now().UTC()}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "owner_scope"}},
		DoUpdates: clause.AssignmentColumns([]string{"answers", "updated_by", "updated_at"}),
	}).Create(&row).Error
}
