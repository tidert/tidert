BEGIN;

ALTER TABLE gateway_usage_events ADD COLUMN IF NOT EXISTS trace_id text;
ALTER TABLE gateway_usage_events ADD COLUMN IF NOT EXISTS parent_span_id text;

COMMIT;
