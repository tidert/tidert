package background

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/safego"
)

const (
	partitionHeadroomDays = 60
	partitionTickInterval = 24 * time.Hour
)

func RunPartitionKeeper(ctx context.Context, pool *db.Pool) {
	if pool == nil || pool.Dialect() != db.Postgres {
		return
	}
	safego.GoForever(ctx, "partition_keeper", func() {
		ticker := time.NewTicker(partitionTickInterval)
		defer ticker.Stop()
		if err := ensurePartitionsAhead(ctx, pool); err != nil {
			log.Warn().Err(err).Msg("partition_keeper initial tick failed")
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := ensurePartitionsAhead(ctx, pool); err != nil {
					log.Warn().Err(err).Msg("partition_keeper tick failed")
				}
			}
		}
	})
}

func ensurePartitionsAhead(ctx context.Context, pool *db.Pool) error {
	var latest *string
	if err := pool.QueryRow(ctx, `
		SELECT MAX(
			(regexp_match(relname, '_(\d{4})_(\d{2})$'))[1] || '-' ||
			(regexp_match(relname, '_(\d{4})_(\d{2})$'))[2]
		)
		FROM pg_class
		WHERE relname LIKE 'gateway_usage_events_____\___'
		  AND relkind = 'r'
		  AND relnamespace = 'public'::regnamespace
	`).Scan(&latest); err != nil {
		return err
	}
	now := time.Now().UTC()
	var frontier time.Time
	if latest != nil && *latest != "" {
		t, err := time.Parse("2006-01", *latest)
		if err != nil {
			frontier = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		} else {
			frontier = t
		}
	} else {
		frontier = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	target := now.AddDate(0, 0, partitionHeadroomDays)
	cursor := frontier
	created := 0
	for !cursor.After(target) {
		_, err := pool.Exec(ctx, `SELECT gateway_create_usage_partition($1)`, cursor.Format("2006-01-02"))
		if err != nil {
			log.Debug().Err(err).Str("month", cursor.Format("2006-01")).Msg("partition function failed (may not exist yet)")
			break
		}
		cursor = cursor.AddDate(0, 1, 0)
		created++
	}
	if created > 0 {
		log.Info().Int("count", created).Str("up_to", target.Format("2006-01-02")).Msg("partition_keeper created partitions")
	}
	return nil
}
