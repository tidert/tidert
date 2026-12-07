-- 004_gateway_api_keys.sql
--
-- Personal API keys (sk-fluxrt-XXX...) — alternative à l'auth JWT.
-- Le user voit ses clés comme chez OpenAI / Anthropic / Mistral :
-- création depuis dashboard, scope par clé, révocation individuelle.
-- Une fois validée, la clé résout vers le MÊME user_id que le JWT du
-- même user, donc le quota / billing / BYOK / plans / stats utilisent
-- la même source de vérité — zéro impact downstream.
--
-- Format wire :  sk-fluxrt-<43-char base64url>     ( = 32 bytes random)
--    Affichage  :  sk-fluxrt-XXXXXXXXXXXX...        (12 premiers chars)
--    Stockage   :  SHA-256(full token) en TEXT hex     (jamais le secret en clair)
--
-- Idempotent : tous les CREATE / CREATE INDEX guardent IF NOT EXISTS.

BEGIN;

CREATE TABLE IF NOT EXISTS gateway_api_keys (
    -- Identité de la clé (PK + référence pour audit/usage).
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),

    -- Owner. user_id vit dans le service auth (fluxrt-auth), donc PAS
    -- de FK cross-DB ici — on stocke juste la valeur. Validation que
    -- l'user_id existe est faite côté CREATE via le JWT du caller.
    user_id      text NOT NULL,

    -- Affichage public ("sk-fluxrt-xK3pQ7vR..." les 12 premiers chars).
    -- Sert au dashboard pour lister les clés sans jamais voir le secret.
    prefix       text NOT NULL,

    -- SHA-256 (64 hex chars) du token complet. La colonne UNIQUE garantit
    -- qu'on ne réuse jamais le même secret par accident — collision SHA-256
    -- sur 32 bytes random = impossible en pratique mais on contraint quand
    -- même côté DB.
    hash         text NOT NULL UNIQUE,

    -- Optionnel : "CI laptop", "Production server", "VS Code Cursor", ...
    name         text,

    -- Scopes : limitent ce que la clé peut faire. Une clé "lecture seule"
    -- a juste {"models:read","usage:read"}. Une clé "auto-deploy" a
    -- {"chat:write","models:read"}. NULL = défaut chat:write + models:read.
    scopes       text[] NOT NULL DEFAULT ARRAY['chat:write','models:read']::text[],

    -- Async update batch (toutes les 5s par lots de 100 max). Sert au
    -- user à voir "cette clé n'a pas été utilisée depuis 30j → safe to revoke".
    last_used_at timestamptz,

    -- NULL = pas d'expiry. Sinon, la clé est rejetée par le verifier après.
    expires_at   timestamptz,

    -- Audit.
    created_at   timestamptz NOT NULL DEFAULT NOW(),

    -- Soft delete. Une clé révoquée n'est jamais purgée — on garde la
    -- ligne pour l'historique d'usage (FK depuis usage_events à venir).
    revoked_at   timestamptz,

    -- Garde-fous applicatifs (l'app doit aussi vérifier).
    CONSTRAINT gateway_api_keys_prefix_len_chk  CHECK (length(prefix) BETWEEN 12 AND 64),
    CONSTRAINT gateway_api_keys_hash_len_chk    CHECK (length(hash) = 64),
    CONSTRAINT gateway_api_keys_expires_future  CHECK (expires_at IS NULL OR expires_at > created_at)
);

-- Hot path du verifier : lookup par hash, partiel WHERE revoked_at IS NULL
-- pour zéro ligne révoquée scannée. Couvrant pour le SELECT du verifier.
CREATE INDEX IF NOT EXISTS gateway_api_keys_hash_active_idx
    ON gateway_api_keys (hash)
    WHERE revoked_at IS NULL;

-- Liste des clés actives d'un user (dashboard `GET /v1/api-keys`).
CREATE INDEX IF NOT EXISTS gateway_api_keys_user_active_idx
    ON gateway_api_keys (user_id, created_at DESC)
    WHERE revoked_at IS NULL;

-- Vue pratique pour les diagnostics admin (ne JAMAIS exposer hors admin).
CREATE OR REPLACE VIEW gateway_api_keys_active AS
    SELECT id, user_id, prefix, name, scopes,
           last_used_at, expires_at, created_at
    FROM gateway_api_keys
    WHERE revoked_at IS NULL
      AND (expires_at IS NULL OR expires_at > NOW());

COMMENT ON TABLE  gateway_api_keys IS
    'Personal API tokens (sk-fluxrt-*). Resolve to the same user_id as the JWT path; zero impact on existing quota/usage/billing.';
COMMENT ON COLUMN gateway_api_keys.hash IS
    'SHA-256 hex of the full token. The secret is shown to the user EXACTLY ONCE at create time and never stored.';

COMMIT;
