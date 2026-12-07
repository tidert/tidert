package background

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/safego"
)

const retentionTickInterval = 24 * time.Hour

func RunRetentionKeeper(ctx context.Context, pool *db.Pool) {
	if pool == nil || !pool.SharedUsers {
		return
	}
	safego.GoForever(ctx, "retention_keeper", func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(60 * time.Second):
		}
		ticker := time.NewTicker(retentionTickInterval)
		defer ticker.Stop()
		if err := retentionSweep(ctx, pool); err != nil {
			log.Warn().Err(err).Msg("retention sweep failed")
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := retentionSweep(ctx, pool); err != nil {
					log.Warn().Err(err).Msg("retention sweep failed")
				}
			}
		}
	})
}

func retentionSweep(ctx context.Context, pool *db.Pool) error {
	rows, err := pool.Query(ctx, `SELECT action_key, retention_days FROM audit_actions_catalog`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type entry struct {
		ActionKey     string
		RetentionDays int
	}
	var catalog []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.ActionKey, &e.RetentionDays); err == nil {
			catalog = append(catalog, e)
		}
	}
	if len(catalog) == 0 {
		return nil
	}
	now := time.Now().UTC()
	totalDeleted := int64(0)
	for _, e := range catalog {
		cutoff := now.AddDate(0, 0, -e.RetentionDays)
		tag, err := pool.Exec(ctx, `DELETE FROM history_log WHERE type=$1 AND ts < $2`, e.ActionKey, cutoff)
		if err == nil {
			totalDeleted += tag.RowsAffected()
		}
		tag2, err2 := pool.Exec(ctx, `DELETE FROM credential_audit WHERE action=$1 AND when_ts < $2`, e.ActionKey, cutoff.Unix())
		if err2 == nil {
			totalDeleted += tag2.RowsAffected()
		}
	}
	if totalDeleted > 0 {
		log.Info().Int64("deleted", totalDeleted).Msg("retention_keeper sweep complete")
	}
	return nil
}
