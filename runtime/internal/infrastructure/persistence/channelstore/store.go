// Package channelstore keeps the messages of the channels in the database shared by the runtime's instances.
package channelstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	cq "github.com/tidert/tidert/runtime/internal/application/background/channelqueue"
)

type itemState string

const (
	itemPending itemState = "pending"
	itemLeased  itemState = "leased"
	itemDone    itemState = "done"
	itemFailed  itemState = "failed"
)

// row is one message on its way in or out.
type row struct {
	ID          uint64       `gorm:"primaryKey;autoIncrement"`
	Direction   cq.Direction `gorm:"size:8;not null;index:idx_channel_items_claim,priority:1"`
	Instance    string       `gorm:"size:191;not null;index"`
	Chat        string       `gorm:"size:191;not null"`
	Lane        string       `gorm:"size:400;not null;index:idx_channel_items_lane"`
	Key         string       `gorm:"size:400;not null;uniqueIndex"`
	Payload     []byte       `gorm:"not null"`
	State       itemState    `gorm:"size:16;not null;index:idx_channel_items_claim,priority:2"`
	Attempts    int          `gorm:"not null;default:0"`
	RunAfter    time.Time    `gorm:"not null;index:idx_channel_items_claim,priority:3"`
	LockedUntil *time.Time
	ClaimToken  string `gorm:"size:64;not null;default:''"`
	LastError   string `gorm:"type:text"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (row) TableName() string { return "channel_items" }

func (r row) item() cq.Item {
	return cq.Item{ID: r.ID, Direction: r.Direction, Instance: r.Instance, Chat: r.Chat, Key: r.Key, Payload: r.Payload, Attempts: r.Attempts, ClaimToken: r.ClaimToken}
}

func newRow(n cq.NewItem, now time.Time) row {
	scope := string(n.Direction) + ":" + n.Instance + ":"
	return row{Direction: n.Direction, Instance: n.Instance, Chat: n.Chat, Lane: scope + n.Chat, Key: scope + n.Key, Payload: n.Payload, State: itemPending, RunAfter: now}
}

type pluginState struct {
	Instance string `gorm:"primaryKey;size:191"`
	Name     string `gorm:"primaryKey;size:191"`
	Value    []byte
}

func (pluginState) TableName() string { return "channel_plugin_state" }

type Store struct {
	db *gorm.DB
}

var _ cq.Store = (*Store)(nil)

func New(db *gorm.DB) (*Store, error) {
	if err := db.AutoMigrate(&row{}, &pluginState{}); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Add(ctx context.Context, items ...cq.NewItem) (int, error) {
	return add(s.db.WithContext(ctx), items)
}

func add(tx *gorm.DB, items []cq.NewItem) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	rows := make([]row, len(items))
	for i, n := range items {
		rows[i] = newRow(n, now)
	}
	res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoNothing: true}).Create(&rows)
	return int(res.RowsAffected), res.Error
}

// The first unfinished item of its lane, due, and not held by a live worker.
const claimable = `direction = @direction AND run_after <= @now
	AND (state = 'pending' OR (state = 'leased' AND locked_until < @now))
	AND NOT EXISTS (SELECT 1 FROM channel_items earlier
		WHERE earlier.lane = channel_items.lane AND earlier.id < channel_items.id AND earlier.state IN ('pending', 'leased'))`

func (s *Store) Claim(ctx context.Context, direction cq.Direction, limit int, lease time.Duration) ([]cq.Item, error) {
	now := time.Now().UTC()
	args := map[string]any{"direction": direction, "now": now}
	token := uuid.NewString()
	var rows []row
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		sel := tx.Model(&row{}).Where(claimable, args).Order("id").Limit(limit)
		if tx.Name() == "postgres" {
			sel = sel.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		var ids []uint64
		if err := sel.Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
			return err
		}
		if err := tx.Model(&row{}).Where("id IN ?", ids).Where(claimable, args).Updates(map[string]any{
			"state": itemLeased, "locked_until": now.Add(lease), "claim_token": token, "attempts": gorm.Expr("attempts + 1"),
		}).Error; err != nil {
			return err
		}
		return tx.Where("claim_token = ?", token).Order("id").Find(&rows).Error
	})
	out := make([]cq.Item, len(rows))
	for i, r := range rows {
		out[i] = r.item()
	}
	return out, err
}

func (s *Store) Extend(ctx context.Context, it cq.Item, lease time.Duration) error {
	return held(s.db.WithContext(ctx), it, map[string]any{"locked_until": time.Now().UTC().Add(lease)})
}

func (s *Store) Finish(ctx context.Context, it cq.Item, produced ...cq.NewItem) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := held(tx, it, map[string]any{"state": itemDone, "locked_until": nil, "claim_token": "", "last_error": ""}); err != nil {
			return err
		}
		_, err := add(tx, produced)
		return err
	})
}

func (s *Store) Retry(ctx context.Context, it cq.Item, after time.Duration, reason string) error {
	return held(s.db.WithContext(ctx), it, map[string]any{
		"state": itemPending, "run_after": time.Now().UTC().Add(after), "locked_until": nil, "claim_token": "", "last_error": reason,
	})
}

func (s *Store) Fail(ctx context.Context, it cq.Item, reason string, produced ...cq.NewItem) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := held(tx, it, map[string]any{"state": itemFailed, "locked_until": nil, "claim_token": "", "last_error": reason}); err != nil {
			return err
		}
		_, err := add(tx, produced)
		return err
	})
}

func held(tx *gorm.DB, it cq.Item, changes map[string]any) error {
	res := tx.Model(&row{}).Where("id = ? AND state = ? AND claim_token = ?", it.ID, itemLeased, it.ClaimToken).Updates(changes)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return cq.ErrLeaseLost
	}
	return nil
}

func (s *Store) PluginState(ctx context.Context, instance, key string) (json.RawMessage, error) {
	var found pluginState
	err := s.db.WithContext(ctx).Where("instance = ? AND name = ?", instance, key).Limit(1).Find(&found).Error
	return found.Value, err
}

func (s *Store) SetPluginState(ctx context.Context, instance, key string, value json.RawMessage) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&pluginState{Instance: instance, Name: key, Value: value}).Error
}
