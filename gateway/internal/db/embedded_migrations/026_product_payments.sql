BEGIN;

CREATE TABLE IF NOT EXISTS gateway_product_payments (
    ref        text PRIMARY KEY,
    user_id    text NOT NULL,
    product    text NOT NULL,
    tier       text NOT NULL,
    months     integer NOT NULL,
    amount     bigint NOT NULL DEFAULT 0,
    currency   text NOT NULL DEFAULT '',
    period_end timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS gateway_product_payments_user ON gateway_product_payments (user_id, product, created_at DESC);

COMMIT;
