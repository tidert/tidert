CREATE TABLE IF NOT EXISTS gateway_stack_applied (
    object TEXT PRIMARY KEY,
    source_fingerprint TEXT NOT NULL,
    live_fingerprint TEXT NOT NULL,
    revision TEXT NOT NULL DEFAULT '',
    applied_by TEXT NOT NULL DEFAULT '',
    applied_at_ns BIGINT NOT NULL,
    pending BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE TABLE IF NOT EXISTS gateway_stack_lock (
    name TEXT PRIMARY KEY,
    holder TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    acquired_at_ns BIGINT NOT NULL,
    expires_at_ns BIGINT NOT NULL
);
