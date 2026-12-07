-- 003_provider_quirks.sql
--
-- Runtime-extensible provider-quirk catalogue.
--
-- The built-in rules in internal/messagenorm/rules_*.go cover every
-- quirk known at build time. This table lets operators ADD new quirks
-- WITHOUT rebuilding the binary, for the day a fresh provider lands
-- with a behaviour we haven't seen yet.
--
-- Encoding model:
--   provider_slug : matches gateway_credentials.provider_slug
--                   ('openai', 'anthropic', etc.) — case-insensitive
--                   match in code.
--   rule_template : one of a small whitelist of template kinds (see
--                   messagenorm/dbquirks_templates.go) — strip_param,
--                   rename_param, add_header, force_field_value, ...
--   params        : jsonb opaque to SQL; each template knows how to
--                   parse it.
--   priority      : ordering hint; lower runs first. Built-in rules
--                   run first regardless; custom rules append in
--                   priority order.
--   enabled       : flip to false to disable without deleting.
--
-- Adding a quirk live:
--   INSERT INTO gateway_provider_quirks
--     (provider_slug, rule_template, params, description)
--   VALUES
--     ('some_new_provider', 'strip_param',
--      '{"name":"experimental_feature"}'::jsonb,
--      'Strip the rogue param that this provider 400s on');
--
-- The gateway picks up the change within ~100 ms via cluster_sync.

BEGIN;

CREATE TABLE IF NOT EXISTS gateway_provider_quirks (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_slug text NOT NULL,
    rule_template text NOT NULL,
    params        jsonb NOT NULL DEFAULT '{}'::jsonb,
    priority      int  NOT NULL DEFAULT 100,
    enabled       boolean NOT NULL DEFAULT true,
    description   text,
    created_at    timestamptz NOT NULL DEFAULT NOW(),
    updated_at    timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS gateway_provider_quirks_slug_idx
    ON gateway_provider_quirks(provider_slug, priority)
    WHERE enabled = true;

COMMIT;
