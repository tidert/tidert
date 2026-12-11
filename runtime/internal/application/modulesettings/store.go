package modulesettings

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

type Sealer interface {
	Seal(plaintext []byte) (string, error)
	Open(encoded string) ([]byte, error)
}

type Store struct {
	db     *gorm.DB
	sealer Sealer
	mu     sync.RWMutex
	cache  map[string]map[string]any
	gen    map[string]uint64
}

func NewStore(db *gorm.DB, sealer Sealer) *Store {
	return &Store{db: db, sealer: sealer, cache: map[string]map[string]any{}, gen: map[string]uint64{}}
}

func cacheKey(userID, appID, moduleID string) string {
	return userID + "|" + appID + "|" + moduleID
}

func (s *Store) Deltas(ctx context.Context, userID, appID, moduleID string) map[string]any {
	if s == nil || s.db == nil || userID == "" || appID == "" || moduleID == "" {
		return nil
	}
	k := cacheKey(userID, appID, moduleID)

	s.mu.RLock()
	if d, ok := s.cache[k]; ok {
		s.mu.RUnlock()
		return d
	}
	genBefore := s.gen[k]
	s.mu.RUnlock()

	d := s.load(ctx, userID, appID, moduleID)
	s.mu.Lock()
	if s.gen[k] == genBefore {
		s.cache[k] = d
	}
	s.mu.Unlock()
	return d
}

func (s *Store) load(ctx context.Context, userID, appID, moduleID string) map[string]any {
	var row models.UserModuleConfig
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND app_id = ? AND module_id = ?", userID, appID, moduleID).
		First(&row).Error; err != nil {
		return map[string]any{}
	}
	plain, err := s.sealer.Open(row.Sealed)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	if len(plain) > 0 {
		_ = json.Unmarshal(plain, &out)
	}
	return out
}

func (s *Store) Set(ctx context.Context, userID, appID, moduleID string, deltas map[string]any) error {
	if deltas == nil {
		deltas = map[string]any{}
	}
	blob, err := json.Marshal(deltas)
	if err != nil {
		return err
	}
	sealed, err := s.sealer.Seal(blob)
	if err != nil {
		return err
	}
	row := models.UserModuleConfig{
		ID:        uuid.NewString(),
		UserID:    userID,
		AppID:     appID,
		ModuleID:  moduleID,
		Sealed:    sealed,
		UpdatedAt: time.Now().UTC(),
	}
	err = s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "app_id"}, {Name: "module_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"sealed", "updated_at"}),
	}).Create(&row).Error

	k := cacheKey(userID, appID, moduleID)
	s.mu.Lock()
	s.gen[k]++
	delete(s.cache, k)
	s.mu.Unlock()
	return err
}
