//go:build integration

package db_test

import (
	"testing"

	"github.com/tidert/tidert/gateway/internal/db/dbtest"
)

func TestWallet_APaidTopUpIsCreditedWithoutADefaultPlan(t *testing.T) {
	pool, ctx := dbtest.Open(t)
	if _, err := pool.Exec(ctx, `INSERT INTO gateway_plans (id, name, quota_def) VALUES ('pro', 'Pro', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO gateway_user_plans (user_id, plan_id) VALUES ('with-plan', 'pro')`); err != nil {
		t.Fatal(err)
	}

	bal, credited, err := pool.CreditOverageTopupOnce(ctx, "cs_1", "with-plan", 5)
	if err != nil || !credited || bal != 5 {
		t.Fatalf("a user on a plan: %v %v %v", bal, credited, err)
	}
	var plan string
	_ = pool.QueryRow(ctx, `SELECT plan_id FROM gateway_user_plans WHERE user_id='with-plan'`).Scan(&plan)
	if plan != "pro" {
		t.Fatalf("crediting the wallet keeps the user's plan, got %q", plan)
	}

	bal, credited, err = pool.CreditOverageTopupOnce(ctx, "cs_2", "no-plan", 3)
	if err != nil || !credited || bal != 3 {
		t.Fatalf("a user with no plan and no default plan: %v %v %v", bal, credited, err)
	}
	if _, credited, _ := pool.CreditOverageTopupOnce(ctx, "cs_2", "no-plan", 3); credited {
		t.Fatal("the same payment is never credited twice")
	}
	if bal, err := pool.CreditOverage(ctx, "no-plan", 1); err != nil || bal != 4 {
		t.Fatalf("an admin grant on the same user: %v %v", bal, err)
	}
}
