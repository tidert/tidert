-- Decision models (typed yes/no, choice and score answers, e.g. Jev)
-- are a modality of their own: allow kind = 'decision'. Idempotent:
-- the constraint is rebuilt with the full list every time.

BEGIN;

ALTER TABLE gateway_models DROP CONSTRAINT IF EXISTS gateway_models_kind_check;
ALTER TABLE gateway_models
    ADD CONSTRAINT gateway_models_kind_check
    CHECK (kind IN ('chat', 'audio', 'image', 'video', 'realtime', 'embedding', 'decision'));

COMMIT;
