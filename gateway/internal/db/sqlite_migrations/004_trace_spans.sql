CREATE TABLE IF NOT EXISTS gateway_trace_spans (
    "trace_id" TEXT NOT NULL,
    "span_id" TEXT NOT NULL,
    "parent_span_id" TEXT,
    "owner_id" TEXT NOT NULL,
    "service" TEXT NOT NULL DEFAULT '',
    "name" TEXT NOT NULL,
    "start_ns" INTEGER NOT NULL,
    "end_ns" INTEGER NOT NULL,
    "status_code" INTEGER NOT NULL DEFAULT 0,
    "status_message" TEXT,
    "is_error" INTEGER NOT NULL DEFAULT 0,
    "cost_usd" REAL NOT NULL DEFAULT 0,
    "app_id" TEXT,
    "session_id" TEXT,
    "attributes" TEXT NOT NULL DEFAULT '{}',
    UNIQUE ("trace_id", "span_id", "start_ns")
);
CREATE INDEX IF NOT EXISTS ix_gateway_trace_spans_trace ON gateway_trace_spans (trace_id);
CREATE INDEX IF NOT EXISTS ix_gateway_trace_spans_roots ON gateway_trace_spans (start_ns DESC) WHERE parent_span_id IS NULL;
CREATE INDEX IF NOT EXISTS ix_gateway_trace_spans_app_roots ON gateway_trace_spans (app_id, start_ns DESC) WHERE parent_span_id IS NULL;
CREATE INDEX IF NOT EXISTS ix_gateway_trace_spans_start ON gateway_trace_spans (start_ns);
