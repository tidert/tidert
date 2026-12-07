CREATE TABLE IF NOT EXISTS gateway_users (
    "user_id" TEXT PRIMARY KEY,
    "email" TEXT,
    "name" TEXT,
    "first_seen_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "last_seen_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX IF NOT EXISTS idx_gateway_users_last_seen ON gateway_users (last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_gateway_users_email ON gateway_users (lower(email));
