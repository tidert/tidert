CREATE TABLE IF NOT EXISTS gateway_session_usage (
    "user_id" TEXT NOT NULL,
    "session_id" TEXT NOT NULL,
    "started_ns" INTEGER NOT NULL,
    "messages" REAL NOT NULL DEFAULT 0,
    "updated_ns" INTEGER NOT NULL,
    PRIMARY KEY ("user_id", "session_id")
);

CREATE INDEX IF NOT EXISTS ix_gateway_session_usage_updated ON gateway_session_usage (updated_ns);
