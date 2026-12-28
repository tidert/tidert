CREATE TABLE IF NOT EXISTS gateway_stack_applied (
    object TEXT PRIMARY KEY,
    source_fingerprint TEXT NOT NULL,
    live_fingerprint TEXT NOT NULL,
    revision TEXT NOT NULL DEFAULT '',
    applied_by TEXT NOT NULL DEFAULT '',
    applied_at_ns INTEGER NOT NULL,
    pending INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS gateway_stack_lock (
    name TEXT PRIMARY KEY,
    holder TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    acquired_at_ns INTEGER NOT NULL,
    expires_at_ns INTEGER NOT NULL
);
