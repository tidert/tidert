BEGIN;

CREATE TABLE IF NOT EXISTS gateway_session_usage (
    user_id text NOT NULL,
    session_id text NOT NULL,
    started_ns bigint NOT NULL,
    messages double precision NOT NULL DEFAULT 0,
    updated_ns bigint NOT NULL,
    PRIMARY KEY (user_id, session_id)
);

CREATE INDEX IF NOT EXISTS ix_gateway_session_usage_updated ON gateway_session_usage (updated_ns);

COMMIT;
