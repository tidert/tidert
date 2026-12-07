-- 030_gateway_users.sql
--
-- The users the gateway has seen, with the email and name their tokens
-- carried. Users belong to the developer's identity provider; this
-- directory only lets the dashboard show who an id is. Written in batches
-- in the background, never on the request path.
--
-- Idempotent : guarded with IF NOT EXISTS.

CREATE TABLE IF NOT EXISTS gateway_users (
    user_id       text PRIMARY KEY,
    email         text,
    name          text,
    first_seen_at timestamptz NOT NULL DEFAULT NOW(),
    last_seen_at  timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_gateway_users_last_seen ON gateway_users (last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_gateway_users_email ON gateway_users (lower(email));
