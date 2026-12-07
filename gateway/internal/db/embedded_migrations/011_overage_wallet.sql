-- Per-user overage WALLET: a persistent USD balance consumed only AFTER the
-- plan allowance (day/week/cycle — whichever binds first) is reached. Unlike
-- the old extra_usage_def ceiling bump, this is real "cash on top":
--   * it survives cycle resets (renewal zeroes counters, NEVER the wallet),
--   * it drains by the real cost of each request served past the plan limit,
--   * when it hits 0 the user is blocked normally, and the cycle resumes clean.
-- Additive + idempotent: existing users get 0, so behaviour is unchanged until
-- an admin (or, later, a self-service Stripe top-up) credits the wallet.
ALTER TABLE gateway_user_plans
  ADD COLUMN IF NOT EXISTS overage_balance_usd numeric NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS overage_granted_total_usd numeric NOT NULL DEFAULT 0;
