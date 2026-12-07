-- 025_gateway_project_mode.sql
--
-- A published project runs in one of two modes:
--   test : its calls are billed on its creator's own plan (to build and try
--          it), with a small cap on end users enforced by the runtime;
--   live : its calls are billed on its own prepaid balance only.
--
-- Usage events of a project are stored under its creator (user_id must be an
-- existing account) and tagged with the project in project_account, so the
-- creator's account deletion still cascades and the project's spend per end
-- user stays queryable.
--
-- Idempotent : guarded with IF NOT EXISTS.

BEGIN;

ALTER TABLE gateway_project_accounts ADD COLUMN IF NOT EXISTS mode text NOT NULL DEFAULT 'test';

ALTER TABLE gateway_usage_events ADD COLUMN IF NOT EXISTS project_account text;

CREATE INDEX IF NOT EXISTS idx_gateway_usage_events_project
    ON gateway_usage_events (project_account, created_at)
    WHERE project_account IS NOT NULL;

COMMIT;
