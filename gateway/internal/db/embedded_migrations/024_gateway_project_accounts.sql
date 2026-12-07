-- 024_gateway_project_accounts.sql
--
-- Published projects (FluxRT as a backend): each project bills its end users
-- on its OWN prepaid USD balance, under its own identity "proj_<project id>",
-- never on the creator's plan. A project has NO plan and no gateway_user_plans
-- row: its balance lives here, served and drained like the overage wallet, and
-- an empty balance blocks. Its API key is a gateway_api_keys row whose user_id
-- is the project identity.
--
-- end_user on usage events attributes a project's spend to each end user, for
-- the creator's per-user statistics. Nullable, no default: instant on a large
-- table, and NULL for every existing and non-project event.
--
-- Idempotent : CREATE / ALTER guard with IF NOT EXISTS.

BEGIN;

CREATE TABLE IF NOT EXISTS gateway_project_accounts (
    id                 text PRIMARY KEY,            -- 'proj_<project id>'
    owner_user_id      text NOT NULL,
    name               text NOT NULL DEFAULT '',
    balance_usd        numeric(14,6) NOT NULL DEFAULT 0 CHECK (balance_usd >= 0),
    granted_total_usd  numeric(14,6) NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT NOW(),
    updated_at         timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_gateway_project_accounts_owner
    ON gateway_project_accounts (owner_user_id);

ALTER TABLE gateway_usage_events ADD COLUMN IF NOT EXISTS end_user text;

COMMIT;
