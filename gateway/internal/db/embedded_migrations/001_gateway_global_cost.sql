-- Org-wide spend ceiling. The gateway tracks every successful chat
-- completion's cost in this append-only table. The in-memory tracker
-- in gateway-go (internal/globalcost) is authoritative within a
-- single process; this table is the durable backing store for boot-
-- time rehydration and multi-instance aggregation.
--
-- Period rollover is handled in code: the tracker computes
-- period_start = UTC truncated to the current day/month and re-uses
-- that key for the whole window. Old periods are kept forever for
-- analytics; prune at the operator's discretion.

CREATE TABLE IF NOT EXISTS gateway_global_cost (
    id           BIGSERIAL PRIMARY KEY,
    period       TEXT        NOT NULL CHECK (period IN ('daily', 'monthly')),
    period_start TIMESTAMPTZ NOT NULL,
    cost_usd     NUMERIC(20, 10) NOT NULL CHECK (cost_usd >= 0),
    recorded_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Hot path: SUM(cost_usd) WHERE period = $1 AND period_start = $2
-- (called once at boot per Hydrate, then cached in-memory).
CREATE INDEX IF NOT EXISTS gateway_global_cost_period_idx
    ON gateway_global_cost (period, period_start);

-- Optional: keep the table bounded. Uncomment + tune retention.
-- DELETE FROM gateway_global_cost WHERE recorded_at < NOW() - INTERVAL '90 days';
