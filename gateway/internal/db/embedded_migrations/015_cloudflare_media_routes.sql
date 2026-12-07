-- 015_cloudflare_media_routes.sql
--
-- 014 declared melotts and flux-1-schnell, but on this gateway the Workers AI
-- endpoint lives on the ROUTES (gateway_routes.base_url), not on the provider.
-- Without a route, resolution falls back to the provider's default credential
-- with no base URL, and gateway-modal then sends the Cloudflare key to OpenAI.
--
-- Give each of the two models a route copied from the Cloudflare route that
-- already serves chat: same credential, same Workers AI base URL, same headers,
-- with the model's own real id. The models are re-pointed at that route's
-- provider so the model row and its route agree. A model that already has a
-- route is left untouched, and nothing happens when no Cloudflare route exists.

WITH src AS (
    SELECT r.credential_id, r.provider_slug, r.compat, r.base_url, r.dispatch_headers
    FROM gateway_routes r
    JOIN gateway_credentials c ON c.id = r.credential_id AND c.status = 'active'
    WHERE r.base_url ILIKE '%api.cloudflare.com%/ai%'
    ORDER BY r.priority ASC, r.updated_at DESC
    LIMIT 1
)
INSERT INTO gateway_routes (id, model_alias, credential_id, priority, provider_slug, real_model_id, compat, base_url, dispatch_headers, updated_at)
SELECT gen_random_uuid(), m.alias, src.credential_id, 0, src.provider_slug, m.real_model_id, src.compat, src.base_url, src.dispatch_headers, NOW()
FROM gateway_models m
CROSS JOIN src
WHERE m.alias IN ('melotts', 'flux-1-schnell')
  AND NOT EXISTS (SELECT 1 FROM gateway_routes x WHERE x.model_alias = m.alias);

UPDATE gateway_models m
SET provider_slug = r.provider_slug, updated_at = NOW()
FROM gateway_routes r
WHERE r.model_alias = m.alias
  AND m.alias IN ('melotts', 'flux-1-schnell')
  AND r.base_url ILIKE '%api.cloudflare.com%/ai%'
  AND m.provider_slug IS DISTINCT FROM r.provider_slug;
