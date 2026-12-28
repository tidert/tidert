ALTER TABLE gateway_stack_applied ADD COLUMN IF NOT EXISTS pending BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE gateway_stack_applied ADD COLUMN IF NOT EXISTS expected_fingerprint TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS gateway_stack_lock (
    name TEXT PRIMARY KEY,
    holder TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    acquired_at_ns BIGINT NOT NULL,
    expires_at_ns BIGINT NOT NULL
);
