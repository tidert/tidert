-- 009_stripe_cycle_reset.sql
--
-- Marks the billing period_start whose per_cycle quota was last reset, so the
-- reconciler can heal a missed invoice.paid renewal webhook (reset per_cycle
-- on a real cycle rollover, not only on a plan change). NULL = not yet
-- observed: the reconciler backfills without resetting, so deploying never
-- mass-resets existing mid-cycle subscribers.

BEGIN;

ALTER TABLE gateway_stripe_customers
    ADD COLUMN IF NOT EXISTS cycle_reset_at timestamptz;

COMMIT;
