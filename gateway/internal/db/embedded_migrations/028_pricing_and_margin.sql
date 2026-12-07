-- 028_pricing_and_margin.sql
--
-- What a call cost the developer and what their user is billed are kept
-- apart:
--   gateway_usage_events.upstream_cost_usd : what the provider charged
--     (the cost it reported, else the model's price list without margin);
--   gateway_usage_events.total_cost_usd    : what the user is billed, as before.
-- Per model, the developer picks where the cost comes from and their margin:
--   pricing_source : 'auto' (the provider's reported cost when there is one,
--                    else the price list) or 'price_list' (always their prices);
--   markup_percent : margin on top of the cost; NULL uses the gateway-wide
--                    default_markup_percent runtime setting (0 when unset).
--
-- Idempotent : guarded with IF NOT EXISTS.

BEGIN;

ALTER TABLE gateway_models ADD COLUMN IF NOT EXISTS pricing_source text NOT NULL DEFAULT 'auto';
ALTER TABLE gateway_models ADD COLUMN IF NOT EXISTS markup_percent double precision;
ALTER TABLE gateway_usage_events ADD COLUMN IF NOT EXISTS upstream_cost_usd double precision NOT NULL DEFAULT 0;

COMMIT;
