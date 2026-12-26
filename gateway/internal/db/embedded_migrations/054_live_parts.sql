BEGIN;

CREATE UNLOGGED TABLE IF NOT EXISTS gateway_live_parts (
    instance_id text PRIMARY KEY,
    updated_at timestamptz NOT NULL,
    part jsonb
);

COMMIT;
