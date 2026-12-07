package quota

import (
	"context"
	"encoding/json"

	"github.com/rs/zerolog/log"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
)

// ResetUserQuota starts a fresh usage period for a user: it zeroes the
// in-memory counters + block AND deletes the persisted counters. Call this
// when a new billing period begins (subscribe / plan upgrade / renewal) so a
// user never carries past consumption into a new subscription period.
func ResetUserQuota(ctx context.Context, dbp *db.Pool, eng *Engine, userID string) error {
	if userID == "" {
		return nil
	}
	if eng != nil {
		eng.ResetUser(userID)
	}
	return dbp.DeleteUserQuotaCounters(ctx, userID)
}

func ResetUserCycle(ctx context.Context, dbp *db.Pool, eng *Engine, userID string) error {
	if userID == "" {
		return nil
	}
	if eng != nil {
		eng.ResetUserWindow(userID, "per_cycle")
	}
	_, err := dbp.Exec(ctx, `DELETE FROM gateway_quota_counters WHERE user_id=$1 AND window_key LIKE '%|per_cycle|%'`, userID)
	return err
}

// AssignUserPlan is the single write path for assigning / changing a user's
// plan: upsert gateway_user_plans, record gateway_user_plan_history, and
// invalidate the local caches (registry resolution + sticky block). The admin
// endpoint, the Stripe webhook, and the billing reconciler all funnel through
// here so there is exactly one place that mutates a user's plan.
//
// `kind` is the change_kind recorded in history ("manual" for admin, "stripe"
// for billing). Pass "" to auto-derive initial/manual/update from the
// previous assignment.
func AssignUserPlan(
	ctx context.Context,
	dbp *db.Pool,
	reg *Registry,
	eng *Engine,
	userID, planID string,
	override json.RawMessage,
	changedBy, kind, reason string,
) error {
	overrideJSON := override
	if len(overrideJSON) == 0 {
		overrideJSON = []byte("{}")
	}

	var previousPlanID *string
	_ = dbp.QueryRow(ctx, `SELECT plan_id FROM gateway_user_plans WHERE user_id=$1`, userID).Scan(&previousPlanID)

	if _, err := dbp.Exec(ctx, `
		INSERT INTO gateway_user_plans (user_id, plan_id, override_quota_def, assigned_at, updated_at, assigned_by)
		VALUES ($1, $2, $3::jsonb, NOW(), NOW(), $4)
		ON CONFLICT (user_id) DO UPDATE
		SET plan_id = EXCLUDED.plan_id,
		    override_quota_def = EXCLUDED.override_quota_def,
		    updated_at = NOW(),
		    assigned_by = EXCLUDED.assigned_by
	`, userID, planID, string(overrideJSON), changedBy); err != nil {
		return err
	}

	changeKind := kind
	if changeKind == "" {
		changeKind = "initial"
		if previousPlanID != nil && *previousPlanID != "" && *previousPlanID != planID {
			changeKind = "manual"
		} else if previousPlanID != nil && *previousPlanID == planID {
			changeKind = "update"
		}
	}
	if previousPlanID == nil || *previousPlanID != planID || changeKind == "initial" {
		// changed_by has a FK to users(id): a real admin id is kept, but system
		// actors ("stripe", "reconcile") aren't users — resolve via subquery so
		// they land as NULL instead of silently failing the whole insert. The
		// actor is still recorded through change_kind + reason.
		actor := `NULLIF($4, '')`
		if dbp.SharedUsers {
			actor = `(SELECT id FROM users WHERE id = $4)`
		}
		if _, herr := dbp.Exec(ctx, `
			INSERT INTO gateway_user_plan_history (user_id, from_plan_id, to_plan_id, changed_by, change_kind, reason, changed_at)
			VALUES ($1, $2, $3, `+actor+`, $5, NULLIF($6,''), NOW())
		`, userID, previousPlanID, planID, changedBy, changeKind, reason); herr != nil {
			log.Warn().Err(herr).Str("user", userID).Str("to_plan", planID).
				Msg("quota: plan-change history insert failed")
		}
	}

	// LOCAL synchronous invalidation. Cluster peers pick it up via the
	// cluster_sync NOTIFY; this keeps THIS instance correct on the next call.
	if reg != nil {
		reg.InvalidateUser(userID)
	}
	if eng != nil {
		eng.ClearBlock(userID)
	}
	return nil
}
