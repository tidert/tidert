-- 010_gateway_models_reasoning_description.sql
--
-- Rounds out gateway_models with the metadata a real model provider must
-- publish to its clients (TideRT is itself a provider now, not only an
-- aggregator): a human description and the reasoning contract.
--
--   description        short human blurb shown in model pickers.
--   supports_reasoning whether the model can produce reasoning at all.
--   reasoning_type     HOW a client asks for it, so the caller knows which
--                      knob to send:
--                        none    — no reasoning.
--                        effort  — an effort level (OpenAI o-series / gpt-5,
--                                  Grok): reasoning_effort=low|medium|high…
--                        budget  — a token budget (Anthropic extended
--                                  thinking, Gemini thinking): budget_tokens.
--                        builtin — always reasons, no control knob (DeepSeek
--                                  R1, QwQ) — reasoning_content just appears.
--   reasoning_levels   for reasoning_type='effort', the allowed values
--                      (e.g. ["minimal","low","medium","high"]). Empty for
--                      the other types.
--
-- These are advisory, non-secret, and exposed on the public /v1/models
-- listing so any client (SDK, daemon, third party) can drive the model
-- correctly without hard-coding per-model quirks.
--
-- Idempotent: ADD COLUMN IF NOT EXISTS keeps re-runs safe.

BEGIN;

ALTER TABLE gateway_models
    ADD COLUMN IF NOT EXISTS description        TEXT,
    ADD COLUMN IF NOT EXISTS supports_reasoning BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS reasoning_type     TEXT,
    ADD COLUMN IF NOT EXISTS reasoning_levels   JSONB  NOT NULL DEFAULT '[]'::jsonb;

COMMIT;
