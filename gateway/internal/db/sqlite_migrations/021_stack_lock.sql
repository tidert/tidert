CREATE TABLE IF NOT EXISTS gateway_stack_lock (
    name TEXT PRIMARY KEY,
    holder TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    acquired_at_ns INTEGER NOT NULL,
    expires_at_ns INTEGER NOT NULL
);
