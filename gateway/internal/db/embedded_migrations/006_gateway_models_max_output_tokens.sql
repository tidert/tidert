-- 006_gateway_models_max_output_tokens.sql
--
-- Adds the `max_output_tokens` cap to gateway_models so /v1/models can
-- surface the provider's per-request output ceiling. Clients use it to
-- pick a sane `max_tokens=` value before they send a request that the
-- upstream would refuse anyway (e.g. OpenAI o1 caps at 100K output;
-- Anthropic Claude caps at 8192 unless extended; etc).
--
-- NULL is the only "unknown" sentinel — we never default to a number
-- because that would silently constrain models we haven't researched.
-- The dashboard form treats NULL as "no cap displayed"; the chat
-- handler does NOT enforce this cap (upstream is the source of truth)
-- but the public listing surfaces it so clients can do the math.
--
-- Idempotent: ADD COLUMN IF NOT EXISTS keeps re-runs safe.

BEGIN;

ALTER TABLE gateway_models
    ADD COLUMN IF NOT EXISTS max_output_tokens INTEGER;

COMMIT;
