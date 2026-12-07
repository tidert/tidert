-- Insert a "loadtest_mock" provider + credential + model + route so
-- the gateway forwards /v1/chat/completions for `model: loadtest-mock`
-- to the local mock upstream instead of a real LLM.
--
-- Run once before launching the harness:
--   psql "$DATABASE_URL" -f tools/loadtest/sql/setup_mock_route.sql
--
-- Clean up after testing:
--   psql "$DATABASE_URL" -f tools/loadtest/sql/teardown_mock_route.sql

BEGIN;

-- Provider: pretends to be an OpenAI-compat host on localhost:9001.
INSERT INTO gateway_providers (slug, compat, base_url, auth_type, archived_at)
VALUES ('loadtest_mock', 'openai_compat', 'http://127.0.0.1:9001', 'api_key', NULL)
ON CONFLICT (slug) DO UPDATE
SET compat = EXCLUDED.compat,
    base_url = EXCLUDED.base_url,
    auth_type = EXCLUDED.auth_type,
    archived_at = NULL;

-- Credential: a placeholder key (the mock doesn't validate). The
-- encrypted_value below is a fixed sentinel; the mock ignores it.
-- (Your master key needs to be set so the cipher can wrap it. If you
-- have an existing real credential row, copy its encrypted_value
-- here to skip re-encrypting.)
INSERT INTO gateway_credentials (id, provider_slug, label, encrypted_value, status, created_at, updated_at)
VALUES (
    '00000000-0000-0000-0000-000000000001'::uuid,
    'loadtest_mock',
    'loadtest mock key',
    -- Replace this empty bytea with a real encrypted value if your
    -- credentials cipher rejects empty input. For mock testing the
    -- gateway will still attempt header injection but the mock
    -- ignores Authorization.
    '\x'::bytea,
    'active',
    NOW(),
    NOW()
)
ON CONFLICT (id) DO UPDATE
SET status = 'active',
    updated_at = NOW();

-- Model alias: what the harness sends in `model: ...`.
INSERT INTO gateway_models (
    alias, provider_slug, real_model_id,
    cost_per_1k_input_tokens, cost_per_1k_output_tokens,
    max_context_tokens, archived_at
)
VALUES (
    'loadtest-mock', 'loadtest_mock', 'mock-model',
    0.0, 0.0,
    32768, NULL
)
ON CONFLICT (alias) DO UPDATE
SET provider_slug = EXCLUDED.provider_slug,
    real_model_id = EXCLUDED.real_model_id,
    archived_at = NULL;

-- Route: tie alias → credential. Priority 0 = top-tier.
INSERT INTO gateway_routes (model_alias, credential_id, provider_slug, real_model_id, priority, updated_at)
VALUES (
    'loadtest-mock',
    '00000000-0000-0000-0000-000000000001'::uuid,
    'loadtest_mock',
    'mock-model',
    0,
    NOW()
)
ON CONFLICT DO NOTHING;

COMMIT;
