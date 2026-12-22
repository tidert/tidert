package channelhost

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrLeaseLost means another worker owns the item now: this one's work on it must not be recorded.
var ErrLeaseLost = errors.New("channel queue: lease lost")

type itemState string

const (
	itemPending itemState = "pending"
	itemLeased  itemState = "leased"
	itemDone    itemState = "done"
	itemFailed  itemState = "failed"
)

type Direction string

const (
	Inbound  Direction = "in"
	Outbound Direction = "out"
)

// Item is one message on its way in or out. Items of one lane (one chat, one direction) are handled in order.
type Item struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement"`
	Direction Direction `gorm:"size:8;not null;index:idx_channel_items_claim,priority:1"`
	Instance  string    `gorm:"size:191;not null;index"`
	Lane      string    `gorm:"size:400;not null;index:idx_channel_items_lane"`
	// Key is the platform's event id, or the idempotency key of a send: the same one is stored once.
	Key         string    `gorm:"size:400;not null;uniqueIndex"`
	Payload     []byte    `gorm:"not null"`
	State       itemState `gorm:"size:16;not null;index:idx_channel_items_claim,priority:2"`
	Attempts    int       `gorm:"not null;default:0"`
	RunAfter    time.Time `gorm:"not null;index:idx_channel_items_claim,priority:3"`
	LockedUntil *time.Time
	ClaimToken  string `gorm:"size:64;not null;default:''"`
	LastError   string `gorm:"type:text"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (Item) TableName() string { return "channel_items" }

type NewItem struct {
	Direction Direction
	Instance  string
	Chat      string
	Key       string
	Payload   []byte
}

func (n NewItem) row(now time.Time) Item {
	scope := string(n.Direction) + ":" + n.Instance + ":"
	return Item{Direction: n.Direction, Instance: n.Instance, Lane: scope + n.Chat, Key: scope + n.Key, Payload: n.Payload, State: itemPending, RunAfter: now}
}

// Queue stores the messages of every channel in the database shared by the runtime's instances.
type Queue struct {
	db *gorm.DB
}

func NewQueue(db *gorm.DB) (*Queue, error) {
	if err := db.AutoMigrate(&Item{}); err != nil {
		return nil, err
	}
	return &Queue{db: db}, nil
}

// Add stores items all together or not at all, and skips the ones already stored. It returns how many are new.
func (q *Queue) Add(ctx context.Context, items ...NewItem) (int, error) {
	return add(q.db.WithContext(ctx), items)
}

func add(tx *gorm.DB, items []NewItem) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	rows := make([]Item, len(items))
	for i, n := range items {
		rows[i] = n.row(now)
	}
	res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoNothing: true}).Create(&rows)
	return int(res.RowsAffected), res.Error
}

// The first unfinished item of its lane, due, and not held by a live worker.
const claimable = `direction = @direction AND run_after <= @now
	AND (state = 'pending' OR (state = 'leased' AND locked_until < @now))
	AND NOT EXISTS (SELECT 1 FROM channel_items earlier
		WHERE earlier.lane = channel_items.lane AND earlier.id < channel_items.id AND earlier.state IN ('pending', 'leased'))`

// Claim leases up to limit items, one per lane.
func (q *Queue) Claim(ctx context.Context, direction Direction, limit int, lease time.Duration) ([]Item, error) {
	now := time.Now().UTC()
	args := map[string]any{"direction": direction, "now": now}
	token := uuid.NewString()
	var out []Item
	err := q.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		sel := tx.Model(&Item{}).Where(claimable, args).Order("id").Limit(limit)
		if tx.Name() == "postgres" {
			sel = sel.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		var ids []uint64
		if err := sel.Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
			return err
		}
		if err := tx.Model(&Item{}).Where("id IN ?", ids).Where(claimable, args).Updates(map[string]any{
			"state": itemLeased, "locked_until": now.Add(lease), "claim_token": token, "attempts": gorm.Expr("attempts + 1"),
		}).Error; err != nil {
			return err
		}
		return tx.Where("claim_token = ?", token).Order("id").Find(&out).Error
	})
	return out, err
}

// Extend keeps a lease while its worker is still at work.
func (q *Queue) Extend(ctx context.Context, it Item, lease time.Duration) error {
	return held(q.db.WithContext(ctx), it, map[string]any{"locked_until": time.Now().UTC().Add(lease)})
}

// Finish ends an item and stores what it produced in the same transaction: an answer is never recorded twice,
// and a message is never marked handled without its answer.
func (q *Queue) Finish(ctx context.Context, it Item, produced ...NewItem) error {
	return q.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := held(tx, it, map[string]any{"state": itemDone, "locked_until": nil, "claim_token": "", "last_error": ""}); err != nil {
			return err
		}
		_, err := add(tx, produced)
		return err
	})
}

// Retry gives an item back, to be claimed again after a delay. Its lane waits for it.
func (q *Queue) Retry(ctx context.Context, it Item, after time.Duration, reason string) error {
	return held(q.db.WithContext(ctx), it, map[string]any{
		"state": itemPending, "run_after": time.Now().UTC().Add(after), "locked_until": nil, "claim_token": "", "last_error": reason,
	})
}

// Fail gives up on an item and frees its lane, storing what the person must be told in the same transaction.
func (q *Queue) Fail(ctx context.Context, it Item, reason string, produced ...NewItem) error {
	return q.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := held(tx, it, map[string]any{"state": itemFailed, "locked_until": nil, "claim_token": "", "last_error": reason}); err != nil {
			return err
		}
		_, err := add(tx, produced)
		return err
	})
}

func held(tx *gorm.DB, it Item, changes map[string]any) error {
	res := tx.Model(&Item{}).Where("id = ? AND state = ? AND claim_token = ?", it.ID, itemLeased, it.ClaimToken).Updates(changes)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrLeaseLost
	}
	return nil
}
