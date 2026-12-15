BEGIN;

-- Who counted a call's tokens: 'provider' when the provider reported its usage, 'gateway' when it sent none and the
-- gateway counted the prompt it sent and the text it received. A gateway count is a last resort, never presented as
-- the provider's.
ALTER TABLE gateway_usage_events ADD COLUMN IF NOT EXISTS usage_source text NOT NULL DEFAULT 'provider';

COMMIT;
