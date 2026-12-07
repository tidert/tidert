-- 007_stripe_billing.sql
--
-- Stripe billing: link a user to a Stripe customer/subscription, and map
-- Stripe prices to existing gateway_plans (tier = plan). The webhook reuses
-- the same gateway_user_plans write path as the admin "assign plan" endpoint,
-- so the quota engine picks up paid subscriptions with zero extra wiring.
--
-- Idempotent: every CREATE guards on IF NOT EXISTS so re-runs at boot are safe.

BEGIN;

-- One row per user that has ever started a Stripe checkout. Holds the
-- customer (stable across subscriptions) + the current subscription's
-- status. The plan itself lives in gateway_user_plans (single source of
-- truth for quota); this table is the billing-side mirror used to render
-- the dashboard and to open the customer portal.
CREATE TABLE IF NOT EXISTS gateway_stripe_customers (
    user_id                text PRIMARY KEY,
    stripe_customer_id     text UNIQUE NOT NULL,
    stripe_subscription_id text,
    subscription_status    text,            -- active | trialing | past_due | canceled | unpaid …
    current_period_end     timestamptz,
    cancel_at_period_end   boolean NOT NULL DEFAULT false,
    created_at             timestamptz NOT NULL DEFAULT NOW(),
    updated_at             timestamptz NOT NULL DEFAULT NOW()
);

-- Reverse lookup customer -> user for webhook events that only carry the
-- customer id (defensive; events we create also carry user_id in metadata).
CREATE INDEX IF NOT EXISTS gateway_stripe_customers_customer_idx
    ON gateway_stripe_customers(stripe_customer_id);

-- Maps a Stripe Price to a gateway plan + billing interval. Seeded by the
-- operator (PUT /admin/billing/price-map) once the Products/Prices exist in
-- the Stripe dashboard. The webhook resolves price -> plan_id through here.
CREATE TABLE IF NOT EXISTS gateway_stripe_price_map (
    stripe_price_id text PRIMARY KEY,
    plan_id         text NOT NULL REFERENCES gateway_plans(id),
    interval        text NOT NULL DEFAULT 'month'   -- 'month' | 'year'
        CHECK (interval IN ('month', 'year')),
    created_at      timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS gateway_stripe_price_map_plan_idx
    ON gateway_stripe_price_map(plan_id);

COMMIT;
