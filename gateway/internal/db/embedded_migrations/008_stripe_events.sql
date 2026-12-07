-- 008_stripe_events.sql
--
-- Webhook idempotency: Stripe may deliver the same event more than once
-- (retries, at-least-once delivery). We record every processed event id so a
-- duplicate is a no-op. Idempotent; safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS gateway_stripe_events (
    event_id     text PRIMARY KEY,
    event_type   text,
    processed_at timestamptz NOT NULL DEFAULT NOW()
);

COMMIT;
