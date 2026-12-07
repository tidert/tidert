-- 013_usage_error_detail.sql
--
-- Records the FINE-GRAINED reason a request failed, alongside the coarse
-- error_class. Until now a failed request stored only error_class
-- ("upstream_error" / "gateway_error"), so every upstream failure looked
-- identical on the dashboard and the real cause (a provider 429, a 5xx, an
-- auth rejection, a network timeout) could only be recovered by grepping logs.
--
-- The gateway already computes all three of these at failure time
-- (classifyBfErr, the upstream HTTP status, and the raw upstream message); it
-- just wasn't persisting them. These columns capture them so the dashboard can
-- show "rate_limit (429)" per row and errors can be studied from the data.
--
--   error_code      classifyBfErr bucket: rate_limit | auth | billing |
--                   upstream_5xx | bad_request | network | unknown
--   upstream_status the provider's HTTP status (e.g. 429); NULL for a
--                   network/timeout error that never got a status
--   error_detail    the raw upstream message, truncated; NULL when none
--
-- All nullable, populated only on failures — successful rows leave them NULL.
-- Idempotent: ADD COLUMN IF NOT EXISTS keeps re-runs safe.

BEGIN;

ALTER TABLE gateway_usage_events
    ADD COLUMN IF NOT EXISTS error_code TEXT;

ALTER TABLE gateway_usage_events
    ADD COLUMN IF NOT EXISTS upstream_status INTEGER;

ALTER TABLE gateway_usage_events
    ADD COLUMN IF NOT EXISTS error_detail TEXT;

COMMIT;
