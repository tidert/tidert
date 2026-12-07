-- 016_openai_voice_models.sql
--
-- Voice agents run on OpenAI: the realtime models for the lowest latency
-- (speech in, speech out, tools, server-side turn detection) and a TTS model
-- for the pipeline engine. Cloudflare's MeloTTS only speaks English in
-- practice, so French voice goes through OpenAI.
--
-- They attach to the OpenAI provider already configured on this gateway (its
-- existing key is reused, nothing secret is touched). Without that provider,
-- nothing is inserted; an alias that already exists is left untouched.
--
-- Prices are OpenAI's list prices, margin carried by token_multiplier (x3).
-- Realtime is billed on the session's input/output tokens (audio dominates):
--   gpt-realtime-2.1        $32 / $64 per 1M audio tokens
--   gpt-realtime-2.1-mini   $10 / $20 per 1M audio tokens
--   gpt-realtime-mini       $10 / $20 per 1M audio tokens (previous generation, kept as a fallback)
-- TTS is billed per character (cost_per_1k_input_tokens = price per 1,000 chars):
--   gpt-4o-mini-tts         about $0.015 per 1,000 characters

WITH oa AS (
    SELECT p.slug
    FROM gateway_providers p
    WHERE p.archived_at IS NULL
      AND (p.slug ILIKE 'openai' OR (p.compat = 'openai' AND COALESCE(p.base_url, '') IN ('', 'https://api.openai.com/v1')))
      AND EXISTS (SELECT 1 FROM gateway_credentials c WHERE c.provider_slug = p.slug AND c.status = 'active')
    ORDER BY (p.slug ILIKE 'openai') DESC, p.created_at
    LIMIT 1
)
INSERT INTO gateway_models (alias, provider_slug, real_model_id,
    cost_per_1k_input_tokens, cost_per_1k_output_tokens, token_multiplier,
    kind, description, is_custom, metadata, created_at, updated_at)
SELECT m.alias, oa.slug, m.alias, m.cost_in, m.cost_out, 3,
    m.kind, m.description, false, '{}'::jsonb, NOW(), NOW()
FROM oa
CROSS JOIN (VALUES
    ('gpt-realtime-2.1-mini', 0.010::numeric, 0.020::numeric, 'realtime',
     'OpenAI realtime speech-to-speech, lowest latency and cost. Default for voice agents.'),
    ('gpt-realtime-2.1', 0.032::numeric, 0.064::numeric, 'realtime',
     'OpenAI realtime speech-to-speech, highest quality.'),
    ('gpt-realtime-mini', 0.010::numeric, 0.020::numeric, 'realtime',
     'OpenAI realtime speech-to-speech, previous generation.'),
    ('gpt-4o-mini-tts', 0.015::numeric, 0::numeric, 'audio',
     'OpenAI text-to-speech for voice agents on the pipeline engine. Natural French and 50+ languages.')
) AS m(alias, cost_in, cost_out, kind, description)
ON CONFLICT (alias) DO NOTHING;
