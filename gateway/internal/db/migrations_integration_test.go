package db

import (
	"context"
	"os"
	"testing"
)

func TestMigrations_ANewDatabaseGetsTheWholeGatewaySchemaAndARerunChangesNothing(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_FRESH_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_FRESH_DSN not set")
	}
	ctx := context.Background()
	pool, err := New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for run := 1; run <= 2; run++ {
		if err := ApplyEmbeddedMigrations(ctx, pool); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}
	for _, table := range []string{
		"gateway_credentials", "gateway_models", "gateway_plans", "gateway_providers", "gateway_routes",
		"gateway_runtime_settings", "gateway_usage_events", "gateway_user_plans", "gateway_user_plan_history",
		"gateway_quota_counters", "gateway_quota_blocks", "gateway_api_keys", "gateway_stripe_customers",
		"gateway_product_subscriptions", "gateway_project_accounts", "gateway_product_payments",
	} {
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass('public.'||$1) IS NOT NULL`, table).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s missing on a new database (%v)", table, err)
		}
	}
	var phone int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE tablename LIKE 'gateway_phone%'`).Scan(&phone)
	if phone != 0 {
		t.Fatalf("a new database has no phone commerce tables, found %d", phone)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO gateway_usage_events (user_id, provider, model, created_at) VALUES ('u1', 'openai', 'gpt-4o-mini', NOW())`); err != nil {
		t.Fatalf("usage of the current month has a partition to land in: %v", err)
	}
}
