//go:build integration

// Integration test for the USD overage WALLET against a REAL Postgres.
// Proves the DB layer (credit / set / debit-floor / load) AND the paying-user
// invariant that matters most: the wallet SURVIVES a cycle reset. Build-tagged
// so it never runs in a normal build/CI/test — only:
//
//	go test -tags=integration -v ./internal/quota/ -run TestIntegration_OverageWallet -timeout 5m
//
// Requires Docker (testcontainers).

package quota

import (
	"context"
	"testing"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
	"github.com/fluxrt/fluxrt/gateway/internal/db/dbtest"
)

// Minimal schema: gateway_user_plans carries the wallet columns exactly as
// migration 011 adds them (DEFAULT 0), plus the counters table the reset path
// deletes. plan_id is nullable here only so the test can seed rows freely; the
// repo methods are UPDATE-only and never depend on it.
func newWalletPool(t *testing.T) (*db.Pool, context.Context) {
	return dbtest.Open(t)
}

func walletBalanceDB(t *testing.T, pool *db.Pool, ctx context.Context, uid string) (float64, float64) {
	t.Helper()
	bal, granted, err := pool.GetOverage(ctx, uid)
	if err != nil {
		t.Fatalf("GetOverage: %v", err)
	}
	return bal, granted
}

func TestIntegration_OverageWallet(t *testing.T) {
	pool, ctx := newWalletPool(t)

	// A default (free) plan must exist so a wallet can attach to a user who has
	// no explicit row (the implicit-default / free case).
	if _, err := pool.Exec(ctx,
		`INSERT INTO gateway_plans (id, name, is_default) VALUES ('free','Free',true),('pro','Pro',false)`); err != nil {
		t.Fatalf("seed plans: %v", err)
	}

	uid := "user-wallet"
	// A paying user already has a plan row (as in production).
	if _, err := pool.Exec(ctx,
		`INSERT INTO gateway_user_plans (user_id, plan_id) VALUES ($1,'pro')`, uid); err != nil {
		t.Fatalf("seed plan row: %v", err)
	}

	// 1) Credit accumulates balance AND lifetime granted total.
	if bal, err := pool.CreditOverage(ctx, uid, 10); err != nil || bal != 10 {
		t.Fatalf("credit #1: bal=%v err=%v (want 10)", bal, err)
	}
	if bal, err := pool.CreditOverage(ctx, uid, 5); err != nil || bal != 15 {
		t.Fatalf("credit #2: bal=%v err=%v (want 15)", bal, err)
	}
	if bal, granted := walletBalanceDB(t, pool, ctx, uid); bal != 15 || granted != 15 {
		t.Fatalf("after credits: bal=%v granted=%v (want 15/15)", bal, granted)
	}

	// 2) Debit drains by real cost; granted_total stays put (audit figure).
	if bal, err := pool.DebitOverage(ctx, uid, 4); err != nil || bal != 11 {
		t.Fatalf("debit: bal=%v err=%v (want 11)", bal, err)
	}
	if _, granted := walletBalanceDB(t, pool, ctx, uid); granted != 15 {
		t.Fatalf("granted_total must not move on debit, got %v", granted)
	}

	// 3) Debit beyond balance floors at 0 (never negative).
	if bal, err := pool.DebitOverage(ctx, uid, 999); err != nil || bal != 0 {
		t.Fatalf("over-debit must floor at 0: bal=%v err=%v", bal, err)
	}

	// 4) Set forces an exact balance; granted_total untouched.
	if bal, err := pool.SetOverage(ctx, uid, 7.5); err != nil || bal != 7.5 {
		t.Fatalf("set: bal=%v err=%v (want 7.5)", bal, err)
	}
	if _, granted := walletBalanceDB(t, pool, ctx, uid); granted != 15 {
		t.Fatalf("granted_total must survive a set, got %v", granted)
	}

	// 5) LoadOverageBalances returns only the positive wallet.
	balances, err := pool.LoadOverageBalances(ctx)
	if err != nil {
		t.Fatalf("LoadOverageBalances: %v", err)
	}
	if balances[uid] != 7.5 {
		t.Fatalf("expected %s -> 7.5 in boot mirror, got %v", uid, balances[uid])
	}

	// 6) A user with NO explicit row (implicit default/free plan) can still be
	// credited: a row is created on the DEFAULT plan to hold the wallet.
	if bal, err := pool.CreditOverage(ctx, "free-user", 8); err != nil || bal != 8 {
		t.Fatalf("credit on default-plan user: bal=%v err=%v (want 8)", bal, err)
	}
	var ghostPlan string
	if err := pool.QueryRow(ctx,
		`SELECT plan_id FROM gateway_user_plans WHERE user_id='free-user'`).Scan(&ghostPlan); err != nil {
		t.Fatalf("free-user row must exist: %v", err)
	}
	if ghostPlan != "free" {
		t.Fatalf("created row must be on the default plan, got plan_id=%q", ghostPlan)
	}

	// 7) THE paying-user invariant: a cycle reset must NOT touch the wallet.
	// Seed a per_cycle counter, run ResetUserQuota (the renewal path), and
	// assert counters are gone but the wallet balance is intact.
	eng := NewEngine(pool, NewRegistry(pool, time.Second, time.Second))
	if _, err := pool.Exec(ctx,
		`INSERT INTO gateway_quota_counters (user_id, metric, window_key, value, reset_at)
		 VALUES ($1,'cost_usd','cost_usd|per_cycle|2000-01-01T00:00:00+00:00',42,'2999-01-01')`, uid); err != nil {
		t.Fatalf("seed counter: %v", err)
	}
	if err := ResetUserQuota(ctx, pool, eng, uid); err != nil {
		t.Fatalf("ResetUserQuota: %v", err)
	}
	var counterCount int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM gateway_quota_counters WHERE user_id=$1`, uid).Scan(&counterCount); err != nil {
		t.Fatalf("count counters: %v", err)
	}
	if counterCount != 0 {
		t.Fatalf("cycle reset must delete counters, %d left", counterCount)
	}
	if bal, granted := walletBalanceDB(t, pool, ctx, uid); bal != 7.5 || granted != 15 {
		t.Fatalf("WALLET MUST SURVIVE THE CYCLE RESET: bal=%v granted=%v (want 7.5/15)", bal, granted)
	}
}

// Self-service top-up must credit EXACTLY once per Stripe session, even if the
// webhook is redelivered — real money, no double credit.
func TestIntegration_OverageTopupIdempotent(t *testing.T) {
	pool, ctx := newWalletPool(t)
	if _, err := pool.Exec(ctx,
		`INSERT INTO gateway_plans (id, name, is_default) VALUES ('free','Free',true)`); err != nil {
		t.Fatalf("seed plan: %v", err)
	}
	uid := "buyer"

	// First delivery of session sess_1 → credits $10, creates the row on the
	// default plan (buyer had none).
	bal, credited, err := pool.CreditOverageTopupOnce(ctx, "sess_1", uid, 10)
	if err != nil || !credited || bal != 10 {
		t.Fatalf("first credit: bal=%v credited=%v err=%v (want 10/true)", bal, credited, err)
	}
	// Redelivery of the SAME session → no double credit.
	bal, credited, err = pool.CreditOverageTopupOnce(ctx, "sess_1", uid, 10)
	if err != nil || credited {
		t.Fatalf("redelivery must be a no-op: credited=%v err=%v", credited, err)
	}
	if b, _ := walletBalanceDB(t, pool, ctx, uid); b != 10 {
		t.Fatalf("balance must stay 10 after redelivery, got %v", b)
	}
	// A DIFFERENT session → credits again (accumulates).
	bal, credited, err = pool.CreditOverageTopupOnce(ctx, "sess_2", uid, 5)
	if err != nil || !credited || bal != 15 {
		t.Fatalf("second session: bal=%v credited=%v err=%v (want 15/true)", bal, credited, err)
	}
	if _, granted := walletBalanceDB(t, pool, ctx, uid); granted != 15 {
		t.Fatalf("granted_total must be 15 after two distinct top-ups, got %v", granted)
	}
}
