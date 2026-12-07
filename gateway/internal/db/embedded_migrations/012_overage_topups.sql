-- Idempotency ledger for self-service overage top-ups. A Stripe webhook can be
-- delivered more than once; crediting the wallet is additive, so we must credit
-- each paid Checkout session EXACTLY once. The credit and the insert here run in
-- one transaction: if the session_id already exists, the top-up is skipped.
CREATE TABLE IF NOT EXISTS gateway_overage_topups (
    session_id  text PRIMARY KEY,           -- Stripe checkout session id
    user_id     text NOT NULL,
    amount_usd  numeric NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS gateway_overage_topups_user_idx
    ON gateway_overage_topups(user_id);
