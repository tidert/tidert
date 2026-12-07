-- 031_price_tiers_and_web_search.sql
--
-- Two prices the per-token list could not express:
--   price_tiers         : prices that apply to a whole request once its input
--                         passes a size, as Anthropic and Gemini bill long
--                         prompts. A JSON array of
--                         {"above_input_tokens": 200000,
--                          "cost_per_1k_input_tokens": ..., "cost_per_1k_output_tokens": ...,
--                          "cost_per_1k_cache_read_tokens": ..., "cost_per_1k_cache_write_tokens": ...};
--                         a price left at 0 keeps the model's own.
--   cost_per_web_search : what one web search made during a call costs.
--
-- Idempotent : guarded with IF NOT EXISTS.

BEGIN;

ALTER TABLE gateway_models ADD COLUMN IF NOT EXISTS price_tiers jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE gateway_models ADD COLUMN IF NOT EXISTS cost_per_web_search numeric(20,12) NOT NULL DEFAULT 0;

COMMIT;
