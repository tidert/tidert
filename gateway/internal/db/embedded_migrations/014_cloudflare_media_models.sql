-- 014_cloudflare_media_models.sql
--
-- Declares the Cloudflare Workers AI media models that gateway-modal can now
-- serve natively: MeloTTS for speech (French and other languages, decoded to
-- 24 kHz PCM for voice agents) and FLUX.1 schnell for images.
--
-- They attach to the Cloudflare provider already configured on this gateway
-- (found by its Workers AI base URL), so the existing credential is reused and
-- nothing secret is touched. When no such provider exists, nothing is inserted.
-- An alias that already exists is left untouched: an admin's later edit wins.
--
-- Pricing follows the gateway conventions, at Cloudflare's list price, with the
-- margin carried by token_multiplier (x3):
--   speech  cost_per_1k_input_tokens  = price per 1,000 characters
--           MeloTTS is $0.0002 per audio minute, about 800 spoken characters,
--           so $0.00025 per 1,000 characters.
--   images  cost_per_1k_output_tokens = price per image x 1000
--           FLUX.1 schnell is $0.0000528 per 512x512 tile + $0.0001056 per step;
--           a 1024x1024 image in 4 steps is 4 tiles + 4 steps = $0.000634.

WITH cf AS (
    SELECT slug
    FROM gateway_providers
    WHERE archived_at IS NULL
      AND (base_url ILIKE '%api.cloudflare.com%/ai%' OR slug ILIKE '%cloudflare%')
    ORDER BY (base_url ILIKE '%api.cloudflare.com%/ai%') DESC, created_at
    LIMIT 1
)
INSERT INTO gateway_models (alias, provider_slug, real_model_id,
    cost_per_1k_input_tokens, cost_per_1k_output_tokens, token_multiplier,
    kind, description, is_custom, metadata, created_at, updated_at)
SELECT m.alias, cf.slug, m.real_model_id, m.cost_in, m.cost_out, 3,
    m.kind, m.description, false, '{}'::jsonb, NOW(), NOW()
FROM cf
CROSS JOIN (VALUES
    ('melotts', '@cf/myshell-ai/melotts', 0.00025::numeric, 0::numeric, 'audio',
     'MeloTTS on Cloudflare Workers AI - natural speech in French, English, Spanish, Chinese, Japanese and Korean. Voice = language code (fr, en...).'),
    ('flux-1-schnell', '@cf/black-forest-labs/flux-1-schnell', 0::numeric, 0.634::numeric, 'image',
     'FLUX.1 schnell on Cloudflare Workers AI - fast, good-quality image generation.')
) AS m(alias, real_model_id, cost_in, cost_out, kind, description)
ON CONFLICT (alias) DO NOTHING;
