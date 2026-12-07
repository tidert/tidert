package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"
)

// ErrNoDefaultPlan is returned by CreditOverage/SetOverage when the user has no
// gateway_user_plans row AND no default plan is configured to attach one to. In
// practice a default (free) plan always exists, so this is a safety net, not a
// normal path — a user on the implicit default gets a row created for them here.
var ErrNoDefaultPlan = errors.New("no default plan configured; cannot create a plan row to hold the wallet")

// Overage WALLET repo methods. NONE of these run on the request hot path:
// LoadOverageBalances runs once at Boot, CreditOverage/SetOverage on an admin
// (or future Stripe) top-up, and DebitOverage from the async post-response
// recorder. The hot-path gate reads the balance from the engine's RAM mirror,
// never from here.

// LoadOverageBalances returns every user whose wallet is non-zero, for the
// engine to mirror into RAM at startup. Zero-balance users are omitted so the
// map stays small (the common case is an empty wallet).
func (p *Pool) LoadOverageBalances(ctx context.Context) (map[string]float64, error) {
	rows, err := p.Query(ctx, `
		SELECT user_id, overage_balance_usd
		FROM gateway_user_plans
		WHERE overage_balance_usd > 0
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]float64)
	for rows.Next() {
		var userID string
		var bal float64
		if err := rows.Scan(&userID, &bal); err != nil {
			return nil, err
		}
		out[userID] = bal
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Project balances must never break the users' wallets (e.g. before
	// migration 024 has run): on error, projects simply stay unfunded (blocked).
	if err := p.loadProjectBalances(ctx, out); err != nil {
		log.Warn().Err(err).Msg("project balances not loaded")
	}
	return out, nil
}

// GetOverage returns the user's current wallet balance and lifetime granted
// total. Used by the admin read path (dashboard), not the hot path.
func (p *Pool) GetOverage(ctx context.Context, userID string) (balance, grantedTotal float64, err error) {
	if IsProjectAccount(userID) {
		a, err := p.GetProjectAccount(ctx, userID)
		if err != nil {
			return 0, 0, err
		}
		return a.BalanceUSD, a.GrantedUSD, nil
	}
	err = p.QueryRow(ctx, `
		SELECT COALESCE(overage_balance_usd, 0), COALESCE(overage_granted_total_usd, 0)
		FROM gateway_user_plans WHERE user_id=$1
	`, userID).Scan(&balance, &grantedTotal)
	return
}

// defaultPlanID resolves the workspace's default (free) plan id — the plan a
// user with no explicit gateway_user_plans row is implicitly on. Used to attach
// a plan_id when we create a row to hold the wallet, so we never insert a NULL
// into a possibly-NOT-NULL, FK-constrained column on the inherited table.
func (p *Pool) defaultPlanID(ctx context.Context) (string, error) {
	return defaultPlanIDOn(ctx, p)
}

type walletQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func defaultPlanIDOn(ctx context.Context, q walletQuerier) (string, error) {
	var id string
	err := q.QueryRow(ctx, `
		SELECT id FROM gateway_plans
		WHERE is_default AND archived_at IS NULL
		ORDER BY id LIMIT 1
	`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoDefaultPlan
	}
	return id, err
}

// walletPlanPlanID is the plan that holds the wallet of a user with no plan
// when no plan is the default: such a user has no limits, and so does it.
const walletPlanPlanID = "wallet"

// walletPlanID is the plan_id to write when crediting a user's wallet: the
// user's own plan when they have one, else the default plan, else a plan
// without limits, so money paid is never refused for want of a plan.
func walletPlanID(ctx context.Context, q walletQuerier, userID string) (string, error) {
	var current string
	err := q.QueryRow(ctx, `SELECT plan_id FROM gateway_user_plans WHERE user_id=$1`, userID).Scan(&current)
	if err == nil {
		return current, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	id, err := defaultPlanIDOn(ctx, q)
	if !errors.Is(err, ErrNoDefaultPlan) {
		return id, err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO gateway_plans (id, name, description, is_default, quota_def)
		VALUES ($1, 'Wallet only', 'No limits. Holds the wallet of a user with no plan while no plan is the default.', FALSE, '{}')
		ON CONFLICT (id) DO NOTHING
	`, walletPlanPlanID)
	return walletPlanPlanID, err
}

// CreditOverage adds cash to the wallet (admin grant or, later, a Stripe
// top-up). Upserts the plan row: a user with no explicit row (i.e. on the
// implicit default/free plan) gets a row created on the DEFAULT plan so the
// wallet can attach — their effective plan is unchanged. Additive: the balance
// accumulates and the lifetime granted total only ever grows.
func (p *Pool) CreditOverage(ctx context.Context, userID string, amountUSD float64) (float64, error) {
	if IsProjectAccount(userID) {
		return p.creditProject(ctx, userID, amountUSD)
	}
	planID, err := walletPlanID(ctx, p, userID)
	if err != nil {
		return 0, err
	}
	var newBalance float64
	err = p.QueryRow(ctx, `
		INSERT INTO gateway_user_plans (user_id, plan_id, overage_balance_usd, overage_granted_total_usd, assigned_at, updated_at)
		VALUES ($1, $3, $2, $2, NOW(), NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			overage_balance_usd = COALESCE(gateway_user_plans.overage_balance_usd, 0) + EXCLUDED.overage_balance_usd,
			overage_granted_total_usd = COALESCE(gateway_user_plans.overage_granted_total_usd, 0) + EXCLUDED.overage_balance_usd,
			updated_at = NOW()
		RETURNING overage_balance_usd
	`, userID, amountUSD, planID).Scan(&newBalance)
	return newBalance, err
}

// SetOverage forces the wallet balance to an exact amount (admin correction).
// Upserts the row on the default plan when missing. On a fresh row the lifetime
// granted total starts at 0 (a correction is not a grant); on an existing row
// it is left untouched. Returns the new balance.
func (p *Pool) SetOverage(ctx context.Context, userID string, amountUSD float64) (float64, error) {
	if IsProjectAccount(userID) {
		return p.setProject(ctx, userID, amountUSD)
	}
	planID, err := walletPlanID(ctx, p, userID)
	if err != nil {
		return 0, err
	}
	var newBalance float64
	err = p.QueryRow(ctx, `
		INSERT INTO gateway_user_plans (user_id, plan_id, overage_balance_usd, overage_granted_total_usd, assigned_at, updated_at)
		VALUES ($1, $3, $2, 0, NOW(), NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			overage_balance_usd = EXCLUDED.overage_balance_usd,
			updated_at = NOW()
		RETURNING overage_balance_usd
	`, userID, amountUSD, planID).Scan(&newBalance)
	return newBalance, err
}

// CreditOverageTopupOnce credits a self-service Stripe top-up EXACTLY once,
// even if the webhook is delivered multiple times. In a single transaction it
// records the Checkout session id (PK, ON CONFLICT DO NOTHING) and, only when
// the row is newly inserted, credits the wallet on the user's row (upserted on
// the default plan). Returns the new balance and whether a credit happened.
// If credit fails, the whole tx rolls back so Stripe's retry credits later —
// the user is never charged without receiving the cash, and never twice.
func (p *Pool) CreditOverageTopupOnce(ctx context.Context, sessionID, userID string, amountUSD float64) (float64, bool, error) {
	project := IsProjectAccount(userID)
	tx, err := p.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after a successful commit
	var planID string
	if !project {
		if planID, err = walletPlanID(ctx, tx, userID); err != nil {
			return 0, false, err
		}
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO gateway_overage_topups (session_id, user_id, amount_usd)
		VALUES ($1, $2, $3) ON CONFLICT (session_id) DO NOTHING
	`, sessionID, userID, amountUSD)
	if err != nil {
		return 0, false, err
	}
	if tag.RowsAffected() == 0 {
		// Already processed — idempotent no-op.
		return 0, false, nil
	}

	var newBalance float64
	if project {
		// No account → the whole tx rolls back; Stripe retries, nothing is lost.
		if err := tx.QueryRow(ctx, creditProjectSQL, userID, amountUSD).Scan(&newBalance); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, false, ErrNoProjectAccount
			}
			return 0, false, err
		}
	} else if err := tx.QueryRow(ctx, `
		INSERT INTO gateway_user_plans (user_id, plan_id, overage_balance_usd, overage_granted_total_usd, assigned_at, updated_at)
		VALUES ($1, $3, $2, $2, NOW(), NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			overage_balance_usd = COALESCE(gateway_user_plans.overage_balance_usd, 0) + EXCLUDED.overage_balance_usd,
			overage_granted_total_usd = COALESCE(gateway_user_plans.overage_granted_total_usd, 0) + EXCLUDED.overage_balance_usd,
			updated_at = NOW()
		RETURNING overage_balance_usd
	`, userID, amountUSD, planID).Scan(&newBalance); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, false, err
	}
	return newBalance, true, nil
}

// DebitOverage atomically subtracts a request's real cost from the wallet,
// floored at 0 so it can never go negative even under concurrent requests /
// multiple instances. Returns the new balance. Called from the async
// post-response recorder, NEVER on the request's critical path.
func (p *Pool) DebitOverage(ctx context.Context, userID string, costUSD float64) (float64, error) {
	if IsProjectAccount(userID) {
		return p.debitProject(ctx, userID, costUSD)
	}
	var newBalance float64
	err := p.QueryRow(ctx, `
		UPDATE gateway_user_plans
		SET overage_balance_usd = GREATEST(0, overage_balance_usd - $2), updated_at = NOW()
		WHERE user_id = $1
		RETURNING overage_balance_usd
	`, userID, costUSD).Scan(&newBalance)
	return newBalance, err
}
