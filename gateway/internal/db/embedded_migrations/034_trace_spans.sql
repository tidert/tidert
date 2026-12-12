BEGIN;

CREATE TABLE IF NOT EXISTS gateway_trace_spans (
    trace_id text NOT NULL,
    span_id text NOT NULL,
    parent_span_id text,
    owner_id text NOT NULL,
    service text NOT NULL DEFAULT '',
    name text NOT NULL,
    start_ns bigint NOT NULL,
    end_ns bigint NOT NULL,
    status_code smallint NOT NULL DEFAULT 0,
    status_message text,
    is_error boolean NOT NULL DEFAULT false,
    cost_usd double precision NOT NULL DEFAULT 0,
    app_id text,
    session_id text,
    attributes jsonb NOT NULL DEFAULT '{}'::jsonb,
    UNIQUE (trace_id, span_id, start_ns)
) PARTITION BY RANGE (start_ns);

CREATE INDEX IF NOT EXISTS ix_gateway_trace_spans_trace ON gateway_trace_spans (trace_id);
CREATE INDEX IF NOT EXISTS ix_gateway_trace_spans_roots ON gateway_trace_spans (start_ns DESC) WHERE parent_span_id IS NULL;
CREATE INDEX IF NOT EXISTS ix_gateway_trace_spans_app_roots ON gateway_trace_spans (app_id, start_ns DESC) WHERE parent_span_id IS NULL;

CREATE OR REPLACE FUNCTION gateway_create_trace_partition(day date) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    lo bigint := (extract(epoch FROM day::timestamp AT TIME ZONE 'UTC') * 1000000000)::bigint;
    hi bigint := (extract(epoch FROM (day + 1)::timestamp AT TIME ZONE 'UTC') * 1000000000)::bigint;
    name text := 'gateway_trace_spans_' || to_char(day, 'YYYYMMDD');
BEGIN
    IF to_regclass('public.' || name) IS NULL THEN
        EXECUTE format('CREATE TABLE %I PARTITION OF gateway_trace_spans FOR VALUES FROM (%s) TO (%s)', name, lo, hi);
    END IF;
END;
$$;

COMMIT;
