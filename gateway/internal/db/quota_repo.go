package db

import (
	"context"
	"time"
)

type QuotaCounter struct {
	UserID    string
	Metric    string
	WindowKey string
	Value     float64
	ResetAt   time.Time
}

type QuotaRepo struct {
	pool *Pool
}

func NewQuotaRepo(pool *Pool) *QuotaRepo { return &QuotaRepo{pool: pool} }

const upsertQuotaSQL = `
INSERT INTO gateway_quota_counters (user_id, metric, window_key, value, reset_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, metric, window_key) DO UPDATE
    SET value = EXCLUDED.value, reset_at = EXCLUDED.reset_at
`

func (r *QuotaRepo) UpsertBatch(ctx context.Context, counters []QuotaCounter) error {
	if len(counters) == 0 {
		return nil
	}
	batch, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer batch.Rollback(ctx)

	for _, c := range counters {
		_, err := batch.Exec(ctx, upsertQuotaSQL,
			c.UserID, c.Metric, c.WindowKey, c.Value, c.ResetAt,
		)
		if err != nil {
			return err
		}
	}
	return batch.Commit(ctx)
}

const readActiveCountersSQL = `
SELECT user_id, metric, window_key, value, reset_at
FROM gateway_quota_counters
WHERE reset_at > NOW()
  AND user_id = $1
`

func (r *QuotaRepo) ActiveForUser(ctx context.Context, userID string) ([]QuotaCounter, error) {
	rows, err := r.pool.Query(ctx, readActiveCountersSQL, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]QuotaCounter, 0, 8)
	for rows.Next() {
		var c QuotaCounter
		if err := rows.Scan(&c.UserID, &c.Metric, &c.WindowKey, &c.Value, &c.ResetAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
