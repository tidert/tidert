-- 023_product_subscriptions.sql
--
-- Products sold on their own (Zuri, …) next to the gateway plans, never mixed
-- with them: a product subscription lives here, not in gateway_user_plans, and
-- what a product's agents consume is counted here, not in the plan counters.

BEGIN;

CREATE TABLE IF NOT EXISTS gateway_product_subscriptions (
    user_id                text NOT NULL,
    product                text NOT NULL,
    tier                   text NOT NULL,
    status                 text NOT NULL,
    billing_interval       text NOT NULL DEFAULT 'month',
    stripe_subscription_id text UNIQUE,
    current_period_start   timestamptz,
    current_period_end     timestamptz,
    cancel_at_period_end   boolean NOT NULL DEFAULT false,
    created_at             timestamptz NOT NULL DEFAULT NOW(),
    updated_at             timestamptz NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, product)
);

CREATE TABLE IF NOT EXISTS gateway_product_usage (
    user_id      text NOT NULL,
    product      text NOT NULL,
    period_start timestamptz NOT NULL,
    cost_usd     double precision NOT NULL DEFAULT 0,
    updated_at   timestamptz NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, product, period_start)
);

COMMIT;
