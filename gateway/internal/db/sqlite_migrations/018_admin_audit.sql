CREATE TABLE IF NOT EXISTS gateway_admin_audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    at_ns INTEGER NOT NULL,
    actor_id TEXT NOT NULL DEFAULT '',
    actor_email TEXT NOT NULL DEFAULT '',
    actor_kind TEXT NOT NULL DEFAULT '',
    method TEXT NOT NULL,
    route TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL,
    target_kind TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL DEFAULT '',
    fields TEXT NOT NULL DEFAULT '',
    status INTEGER NOT NULL,
    duration_ns INTEGER NOT NULL DEFAULT 0,
    ip TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    instance_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS ix_gateway_admin_audit_at ON gateway_admin_audit (at_ns DESC, id DESC);
CREATE INDEX IF NOT EXISTS ix_gateway_admin_audit_actor ON gateway_admin_audit (actor_id, at_ns DESC);
CREATE INDEX IF NOT EXISTS ix_gateway_admin_audit_target ON gateway_admin_audit (target_kind, target_id, at_ns DESC);
