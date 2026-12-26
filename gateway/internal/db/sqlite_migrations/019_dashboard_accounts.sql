CREATE TABLE IF NOT EXISTS gateway_dashboard_accounts (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    setup_slot INTEGER UNIQUE CHECK (setup_slot = 1),
    created_at_ns INTEGER NOT NULL,
    last_login_ns INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS gateway_dashboard_sessions (
    token_hash TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES gateway_dashboard_accounts (id) ON DELETE CASCADE,
    created_at_ns INTEGER NOT NULL,
    expires_at_ns INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_gateway_dashboard_sessions_expires ON gateway_dashboard_sessions (expires_at_ns);

CREATE TABLE IF NOT EXISTS gateway_setup (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    finished_at_ns INTEGER NOT NULL,
    skipped INTEGER NOT NULL DEFAULT 0,
    finished_by TEXT NOT NULL DEFAULT ''
);
