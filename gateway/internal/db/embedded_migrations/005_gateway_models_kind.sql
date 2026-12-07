-- 005_gateway_models_kind.sql
--
-- Adds the `kind` modality tag to gateway_models so /v1/models can
-- expose each model's modality (chat, audio, image, video, realtime)
-- to clients. The gateway already routes traffic by alias → provider;
-- this column is purely descriptive — what surface the model lives on.
--
-- Default is 'chat' since the overwhelming majority of LLM aliases
-- target /v1/chat/completions. The backfill below tags audio/image/
-- video/realtime models by matching their alias against known patterns
-- (case-insensitive). Operators can override via /admin/models PATCH
-- if the heuristic mistags an exotic alias.
--
-- Allowed values are constrained via CHECK so a typo at insert time
-- doesn't silently create a 6th modality the front-end can't render.
--
-- Idempotent: re-running this migration is a no-op (ADD COLUMN IF
-- NOT EXISTS + UPDATE only rewrites rows whose kind is still the
-- default 'chat', so a Phase 2 backfill from richer metadata won't
-- be undone).

BEGIN;

ALTER TABLE gateway_models
    ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'chat';

-- Allowed-values constraint. Added IF NOT EXISTS would be nice but
-- Postgres lacks that for constraints; we add it inside a DO block
-- that checks pg_constraint first so the migration stays idempotent.
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'gateway_models_kind_check'
    ) THEN
        ALTER TABLE gateway_models
            ADD CONSTRAINT gateway_models_kind_check
            CHECK (kind IN ('chat', 'audio', 'image', 'video', 'realtime', 'embedding'));
    END IF;
END$$;

-- Backfill: only touch rows still at the default 'chat'. This is
-- safe to re-run — once an operator has set a kind explicitly, the
-- WHERE clause leaves it alone.
UPDATE gateway_models
SET kind = 'audio'
WHERE kind = 'chat'
  AND (
    alias ILIKE '%tts%'
    OR alias ILIKE '%speech%'
    OR alias ILIKE '%whisper%'
    OR alias ILIKE '%audio%'
    OR alias ILIKE '%voice%'
    OR alias ILIKE '%eleven%'
    OR alias ILIKE '%deepgram%'
    OR real_model_id ILIKE 'tts-%'
    OR real_model_id ILIKE 'whisper-%'
    OR real_model_id ILIKE 'eleven_%'
  );

UPDATE gateway_models
SET kind = 'image'
WHERE kind = 'chat'
  AND (
    alias ILIKE '%dall-e%'
    OR alias ILIKE '%dalle%'
    OR alias ILIKE '%flux%'
    OR alias ILIKE '%sd3%'
    OR alias ILIKE '%sdxl%'
    OR alias ILIKE '%stability%'
    OR alias ILIKE '%image%'
    OR alias ILIKE '%midjourney%'
    OR alias ILIKE '%imagen%'
    OR real_model_id ILIKE 'dall-e%'
    OR real_model_id ILIKE 'sd3%'
    OR real_model_id ILIKE 'fal-ai/flux%'
  );

UPDATE gateway_models
SET kind = 'video'
WHERE kind = 'chat'
  AND (
    alias ILIKE '%video%'
    OR alias ILIKE '%veo%'
    OR alias ILIKE '%kling%'
    OR alias ILIKE '%luma%'
    OR alias ILIKE '%runway%'
    OR alias ILIKE '%sora%'
    OR alias ILIKE '%pika%'
    OR real_model_id ILIKE 'fal-ai/veo%'
    OR real_model_id ILIKE 'fal-ai/kling%'
    OR real_model_id ILIKE 'fal-ai/luma%'
  );

UPDATE gateway_models
SET kind = 'realtime'
WHERE kind = 'chat'
  AND (
    alias ILIKE '%realtime%'
    OR real_model_id ILIKE '%realtime%'
  );

UPDATE gateway_models
SET kind = 'embedding'
WHERE kind = 'chat'
  AND (
    alias ILIKE '%embed%'
    OR alias ILIKE '%text-embedding%'
    OR real_model_id ILIKE 'text-embedding%'
    OR real_model_id ILIKE 'embed-%'
  );

CREATE INDEX IF NOT EXISTS gateway_models_kind_idx ON gateway_models (kind);

COMMIT;
