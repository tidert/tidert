-- 002_credential_categories.sql
--
-- Tier-based access control + per-category failure policy.
--
-- Model: same model alias visible to every plan ("claude-sonnet-4-7"),
-- internal routing picks the credential whose category is in the
-- caller's plan.allowed_categories. Each credential carries its own
-- tier (free / pro / enterprise / custom) and the category carries
-- the failure-handling policy (fails_before_block, default_cooldown,
-- max_attempts, auto_race).
--
-- Idempotent: every CREATE / ALTER guards on IF NOT EXISTS so re-runs
-- on an already-migrated DB are safe.

BEGIN;

CREATE TABLE IF NOT EXISTS gateway_credential_categories (
    slug                text PRIMARY KEY,
    name                text NOT NULL,
    description         text,
    display_order       int  NOT NULL DEFAULT 100,
    -- Failure policy applied to every credential in this category.
    -- The chat dispatcher reads these to decide how aggressively to
    -- mark a credential blocked and how far to cascade on failure.
    fails_before_block  int  NOT NULL DEFAULT 3
        CHECK (fails_before_block BETWEEN 1 AND 100),
    default_cooldown_s  int  NOT NULL DEFAULT 30
        CHECK (default_cooldown_s BETWEEN 1 AND 86400),
    max_attempts        int  NOT NULL DEFAULT 3
        CHECK (max_attempts BETWEEN 1 AND 50),
    -- When true, the chat handler will automatically fire 2 parallel
    -- requests across the top-2 routes in this category (latency
    -- hedging). Pay the second-request cost only when it is free (i.e.
    -- only for categories where every credential is free-tier).
    auto_race           boolean NOT NULL DEFAULT false,
    created_at          timestamptz NOT NULL DEFAULT NOW(),
    updated_at          timestamptz NOT NULL DEFAULT NOW()
);

-- Seed defaults. Operator can edit / rename / add categories later.
INSERT INTO gateway_credential_categories
    (slug, name, description, display_order, fails_before_block, default_cooldown_s, max_attempts, auto_race)
VALUES
    ('free',
     'Free tier',
     'Free-tier provider keys (Groq free, NVIDIA NIM trial, Cerebras free, DeepSeek promo, etc.). Fail-fast on first 429, cascade aggressively, auto-race two parallels because cost is zero.',
     10,  1, 30, 10, true),
    ('pro',
     'Pro tier',
     'Paid provider keys (BYOK or org-paid). Tolerate 3 fails before blocking, conservative cascade.',
     20,  3, 30, 3, false),
    ('enterprise',
     'Enterprise tier',
     'Enterprise / contract keys with SLAs. Tolerate 5 fails, longer cooldown, only escalate when truly broken.',
     30,  5, 60, 5, false)
ON CONFLICT (slug) DO NOTHING;

-- Credentials gain a category tag. NULL = "uncategorized" (legacy /
-- catch-all; behaves as "any plan with allowed_categories=NULL can see it,
-- plans with a strict list cannot").
ALTER TABLE gateway_credentials
    ADD COLUMN IF NOT EXISTS category text
        REFERENCES gateway_credential_categories(slug) ON UPDATE CASCADE ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS gateway_credentials_category_idx
    ON gateway_credentials(category) WHERE category IS NOT NULL;

-- Plans gain an allowed-categories whitelist. NULL = legacy behaviour
-- (every credential is reachable). Empty array = no credential is
-- reachable (locked plan, used for test only). ['free'] = strict free.
ALTER TABLE gateway_plans
    ADD COLUMN IF NOT EXISTS allowed_categories text[] DEFAULT NULL;

COMMIT;
