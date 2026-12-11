//go:build integration

// Project prepaid accounts against a REAL Postgres, through the real migration:
//
//	go test -tags=integration -v ./internal/quota/ -run TestIntegration_Project -timeout 5m

package quota

import (
	"context"
	"errors"
	"testing"

	"github.com/tidert/tidert/gateway/internal/db"
	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func newProjectPool(t *testing.T) (*db.Pool, context.Context) {
	return dbtest.Open(t)
}

func TestIntegration_ProjectBalanceNeverTouchesPlans(t *testing.T) {
	// Deliberately NO default plan: a regular user's wallet is still credited
	// (on a plan without limits), a project's balance never gets a plan row.
	pool, ctx := newProjectPool(t)
	if bal, err := pool.CreditOverage(ctx, "user-x", 10); err != nil || bal != 10 {
		t.Fatalf("regular user without default plan: bal=%v err=%v", bal, err)
	}

	if _, err := pool.CreditOverage(ctx, "proj_missing", 10); !errors.Is(err, db.ErrNoProjectAccount) {
		t.Fatalf("credit on a missing project: want ErrNoProjectAccount, got %v", err)
	}

	id := "proj_p1"
	if _, err := pool.EnsureProjectAccount(ctx, id, "creator-1", "Support"); err != nil {
		t.Fatal(err)
	}
	if bal, err := pool.CreditOverage(ctx, id, 10); err != nil || bal != 10 {
		t.Fatalf("credit: bal=%v err=%v", bal, err)
	}
	if bal, err := pool.DebitOverage(ctx, id, 4); err != nil || bal != 6 {
		t.Fatalf("debit: bal=%v err=%v", bal, err)
	}
	if bal, err := pool.DebitOverage(ctx, id, 100); err != nil || bal != 0 {
		t.Fatalf("debit past the balance floors at 0: bal=%v err=%v", bal, err)
	}
	if bal, granted := walletBalanceDB(t, pool, ctx, id); bal != 0 || granted != 10 {
		t.Fatalf("after drain: bal=%v granted=%v (want 0/10)", bal, granted)
	}

	var plans int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM gateway_user_plans WHERE user_id LIKE 'proj_%'`).Scan(&plans); err != nil || plans != 0 {
		t.Fatalf("a project must never get a plan row: count=%d err=%v", plans, err)
	}

	again, err := pool.EnsureProjectAccount(ctx, id, "someone-else", "Renamed")
	if err != nil || again.OwnerUserID != "creator-1" || again.Name != "Renamed" {
		t.Fatalf("re-ensure must keep owner and balance: %+v err=%v", again, err)
	}
}

func TestIntegration_ProjectTopupOnceAndLoad(t *testing.T) {
	pool, ctx := newProjectPool(t)
	id := "proj_p2"
	if _, err := pool.EnsureProjectAccount(ctx, id, "creator-2", "Shop"); err != nil {
		t.Fatal(err)
	}
	bal, credited, err := pool.CreditOverageTopupOnce(ctx, "cs_1", id, 25)
	if err != nil || !credited || bal != 25 {
		t.Fatalf("topup: bal=%v credited=%v err=%v", bal, credited, err)
	}
	if _, credited, err := pool.CreditOverageTopupOnce(ctx, "cs_1", id, 25); err != nil || credited {
		t.Fatalf("replayed webhook must not credit twice: credited=%v err=%v", credited, err)
	}

	// Topup for a project that does not exist: nothing recorded, so a retry
	// after the account exists still credits.
	if _, _, err := pool.CreditOverageTopupOnce(ctx, "cs_2", "proj_nope", 5); !errors.Is(err, db.ErrNoProjectAccount) {
		t.Fatalf("topup on missing project: want ErrNoProjectAccount, got %v", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM gateway_overage_topups WHERE session_id = 'cs_2'`).Scan(&n)
	if n != 0 {
		t.Fatal("a failed project topup must roll back its ledger row")
	}

	balances, err := pool.LoadOverageBalances(ctx)
	if err != nil || balances[id] != 25 {
		t.Fatalf("engine boot must see the project balance: %v err=%v", balances, err)
	}

	if a, err := pool.SetProjectMode(ctx, id, db.ProjectModeLive); err != nil || a.Mode != "live" {
		t.Fatalf("go live: %+v err=%v", a, err)
	}
	e := NewEngine(pool, NewRegistry(nil, 0, 0))
	e.RefreshOverage(ctx)
	if got := e.BillingIdentity(id); got != id {
		t.Fatalf("engine must load the live mode from the DB, bills %q", got)
	}
	if block, overage := e.CheckWithOverage(ctx, id); block != nil || !overage {
		t.Fatalf("funded project must be served on its balance: block=%+v overage=%v", block, overage)
	}
	if block, _ := e.CheckWithOverage(ctx, "proj_p_empty"); block == nil {
		t.Fatal("unknown or empty project must be blocked")
	}
}
