-- The gateway schema for SQLite. Generated from the Postgres schema the
-- embedded migrations build; timestamps are UTC text, JSON and arrays are text.

CREATE TABLE IF NOT EXISTS gateway_api_keys (
    "id" TEXT NOT NULL DEFAULT (lower(hex(randomblob(4))||'-'||hex(randomblob(2))||'-4'||substr(hex(randomblob(2)),2)||'-'||substr('89ab',1+abs(random())%4,1)||substr(hex(randomblob(2)),2)||'-'||hex(randomblob(6)))),
    "user_id" TEXT NOT NULL,
    "prefix" TEXT NOT NULL,
    "hash" TEXT NOT NULL,
    "name" TEXT,
    "scopes" TEXT NOT NULL DEFAULT '["chat:write", "models:read"]',
    "last_used_at" TEXT,
    "expires_at" TEXT,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "revoked_at" TEXT,
    PRIMARY KEY ("id"),
    CHECK (((expires_at IS NULL) OR (expires_at > created_at))),
    UNIQUE (hash),
    CHECK ((length(hash) = 64)),
    CHECK (((length(prefix) >= 12) AND (length(prefix) <= 64)))
);

CREATE TABLE IF NOT EXISTS gateway_credential_categories (
    "slug" TEXT NOT NULL,
    "name" TEXT NOT NULL,
    "description" TEXT,
    "display_order" INTEGER NOT NULL DEFAULT 100,
    "fails_before_block" INTEGER NOT NULL DEFAULT 3,
    "default_cooldown_s" INTEGER NOT NULL DEFAULT 30,
    "max_attempts" INTEGER NOT NULL DEFAULT 3,
    "auto_race" INTEGER NOT NULL DEFAULT 0,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY ("slug"),
    CHECK (((default_cooldown_s >= 1) AND (default_cooldown_s <= 86400))),
    CHECK (((fails_before_block >= 1) AND (fails_before_block <= 100))),
    CHECK (((max_attempts >= 1) AND (max_attempts <= 50)))
);

CREATE TABLE IF NOT EXISTS gateway_credentials (
    "id" TEXT NOT NULL DEFAULT (lower(hex(randomblob(4))||'-'||hex(randomblob(2))||'-4'||substr(hex(randomblob(2)),2)||'-'||substr('89ab',1+abs(random())%4,1)||substr(hex(randomblob(2)),2)||'-'||hex(randomblob(6)))),
    "provider_slug" TEXT NOT NULL,
    "label" TEXT NOT NULL,
    "encrypted_value" BLOB NOT NULL,
    "cipher_version" INTEGER NOT NULL DEFAULT 1,
    "status" TEXT NOT NULL DEFAULT 'active',
    "last_used_at" TEXT,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "created_by" TEXT,
    "live_pool" INTEGER NOT NULL DEFAULT 1,
    "category" TEXT,
    PRIMARY KEY ("id"),
    FOREIGN KEY (category) REFERENCES gateway_credential_categories(slug) ON UPDATE CASCADE ON DELETE SET NULL,
    FOREIGN KEY (provider_slug) REFERENCES gateway_providers(slug) ON DELETE CASCADE,
    UNIQUE (provider_slug, label)
);

CREATE TABLE IF NOT EXISTS gateway_global_cost (
    "id" INTEGER PRIMARY KEY AUTOINCREMENT,
    "period" TEXT NOT NULL,
    "period_start" TEXT NOT NULL,
    "cost_usd" REAL NOT NULL,
    "recorded_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    CHECK ((cost_usd >= (0))),
    CHECK ((period IN ('daily', 'monthly')))
);

CREATE TABLE IF NOT EXISTS gateway_models (
    "alias" TEXT NOT NULL,
    "provider_slug" TEXT NOT NULL,
    "real_model_id" TEXT NOT NULL,
    "cost_per_1k_input_tokens" REAL NOT NULL DEFAULT 0,
    "cost_per_1k_output_tokens" REAL NOT NULL DEFAULT 0,
    "max_context_tokens" INTEGER,
    "is_custom" INTEGER NOT NULL DEFAULT 0,
    "metadata" TEXT NOT NULL DEFAULT '{}',
    "archived_at" TEXT,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "cost_per_1k_cache_read_tokens" REAL NOT NULL DEFAULT '0',
    "cost_per_1k_cache_write_tokens" REAL NOT NULL DEFAULT '0',
    "cost_per_minute_audio" REAL NOT NULL DEFAULT '0',
    "token_multiplier" REAL NOT NULL DEFAULT 1.0,
    "kind" TEXT NOT NULL DEFAULT 'chat',
    "max_output_tokens" INTEGER,
    "description" TEXT,
    "supports_reasoning" INTEGER NOT NULL DEFAULT 0,
    "reasoning_type" TEXT,
    "reasoning_levels" TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY ("alias"),
    CHECK ((kind IN ('chat', 'audio', 'image', 'video', 'realtime', 'embedding', 'decision'))),
    FOREIGN KEY (provider_slug) REFERENCES gateway_providers(slug) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS gateway_overage_topups (
    "session_id" TEXT NOT NULL,
    "user_id" TEXT NOT NULL,
    "amount_usd" REAL NOT NULL,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY ("session_id")
);

CREATE TABLE IF NOT EXISTS gateway_plans (
    "id" TEXT NOT NULL,
    "name" TEXT NOT NULL,
    "description" TEXT,
    "is_default" INTEGER NOT NULL DEFAULT 0,
    "quota_def" TEXT NOT NULL DEFAULT '{}',
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "monthly_price_cents" INTEGER NOT NULL DEFAULT 0,
    "annual_price_cents" INTEGER NOT NULL DEFAULT 0,
    "currency" TEXT NOT NULL DEFAULT 'USD',
    "stripe_price_id_monthly" TEXT,
    "stripe_price_id_annual" TEXT,
    "icon" TEXT,
    "color" TEXT,
    "badge" TEXT,
    "sort_order" INTEGER NOT NULL DEFAULT 100,
    "archived_at" TEXT,
    "visibility" TEXT NOT NULL DEFAULT 'public',
    "allowed_categories" TEXT,
    PRIMARY KEY ("id")
);

CREATE TABLE IF NOT EXISTS gateway_product_payments (
    "ref" TEXT NOT NULL,
    "user_id" TEXT NOT NULL,
    "product" TEXT NOT NULL,
    "tier" TEXT NOT NULL,
    "months" INTEGER NOT NULL,
    "amount" INTEGER NOT NULL DEFAULT 0,
    "currency" TEXT NOT NULL DEFAULT '',
    "period_end" TEXT NOT NULL,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY ("ref")
);

CREATE TABLE IF NOT EXISTS gateway_product_subscriptions (
    "user_id" TEXT NOT NULL,
    "product" TEXT NOT NULL,
    "tier" TEXT NOT NULL,
    "status" TEXT NOT NULL,
    "billing_interval" TEXT NOT NULL DEFAULT 'month',
    "stripe_subscription_id" TEXT,
    "current_period_start" TEXT,
    "current_period_end" TEXT,
    "cancel_at_period_end" INTEGER NOT NULL DEFAULT 0,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY ("user_id", "product"),
    UNIQUE (stripe_subscription_id)
);

CREATE TABLE IF NOT EXISTS gateway_product_usage (
    "user_id" TEXT NOT NULL,
    "product" TEXT NOT NULL,
    "period_start" TEXT NOT NULL,
    "cost_usd" REAL NOT NULL DEFAULT 0,
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY ("user_id", "product", "period_start")
);

CREATE TABLE IF NOT EXISTS gateway_project_accounts (
    "id" TEXT NOT NULL,
    "owner_user_id" TEXT NOT NULL,
    "name" TEXT NOT NULL DEFAULT '',
    "balance_usd" REAL NOT NULL DEFAULT 0,
    "granted_total_usd" REAL NOT NULL DEFAULT 0,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "mode" TEXT NOT NULL DEFAULT 'test',
    PRIMARY KEY ("id"),
    CHECK ((balance_usd >= (0)))
);

CREATE TABLE IF NOT EXISTS gateway_provider_quirks (
    "id" TEXT NOT NULL DEFAULT (lower(hex(randomblob(4))||'-'||hex(randomblob(2))||'-4'||substr(hex(randomblob(2)),2)||'-'||substr('89ab',1+abs(random())%4,1)||substr(hex(randomblob(2)),2)||'-'||hex(randomblob(6)))),
    "provider_slug" TEXT NOT NULL,
    "rule_template" TEXT NOT NULL,
    "params" TEXT NOT NULL DEFAULT '{}',
    "priority" INTEGER NOT NULL DEFAULT 100,
    "enabled" INTEGER NOT NULL DEFAULT 1,
    "description" TEXT,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY ("id")
);

CREATE TABLE IF NOT EXISTS gateway_providers (
    "slug" TEXT NOT NULL,
    "name" TEXT NOT NULL,
    "base_url" TEXT,
    "compat" TEXT NOT NULL DEFAULT 'openai',
    "env_var" TEXT,
    "metadata" TEXT NOT NULL DEFAULT '{}',
    "archived_at" TEXT,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "auth_type" TEXT NOT NULL DEFAULT 'api_key',
    "auth_schema" TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY ("slug")
);

CREATE TABLE IF NOT EXISTS gateway_quota_blocks (
    "user_id" TEXT NOT NULL,
    "blocked_until" TEXT NOT NULL,
    "reason" TEXT NOT NULL,
    "metric" TEXT NOT NULL,
    "window" TEXT NOT NULL,
    "limit_value" REAL NOT NULL,
    "actual_value" REAL NOT NULL,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "triggered_by_run_id" TEXT,
    "notify_after_at" TEXT,
    "cleared_at" TEXT,
    "cleared_by" TEXT,
    PRIMARY KEY ("user_id")
);

CREATE TABLE IF NOT EXISTS gateway_quota_counters (
    "id" INTEGER PRIMARY KEY AUTOINCREMENT,
    "user_id" TEXT NOT NULL,
    "metric" TEXT NOT NULL,
    "window_key" TEXT NOT NULL,
    "value" REAL NOT NULL DEFAULT '0',
    "reset_at" TEXT NOT NULL,
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (user_id, metric, window_key)
);

CREATE TABLE IF NOT EXISTS gateway_routes (
    "model_alias" TEXT NOT NULL,
    "credential_id" TEXT NOT NULL,
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "id" TEXT NOT NULL DEFAULT (lower(hex(randomblob(4))||'-'||hex(randomblob(2))||'-4'||substr(hex(randomblob(2)),2)||'-'||substr('89ab',1+abs(random())%4,1)||substr(hex(randomblob(2)),2)||'-'||hex(randomblob(6)))),
    "priority" INTEGER NOT NULL DEFAULT 0,
    "provider_slug" TEXT NOT NULL,
    "real_model_id" TEXT NOT NULL,
    "compat" TEXT NOT NULL,
    "base_url" TEXT,
    "dispatch_headers" TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY ("id"),
    FOREIGN KEY (credential_id) REFERENCES gateway_credentials(id) ON DELETE RESTRICT,
    FOREIGN KEY (model_alias) REFERENCES gateway_models(alias) ON DELETE CASCADE,
    FOREIGN KEY (provider_slug) REFERENCES gateway_providers(slug) ON DELETE RESTRICT,
    UNIQUE (model_alias, credential_id)
);

CREATE TABLE IF NOT EXISTS gateway_runtime_settings (
    "key" TEXT NOT NULL,
    "value" TEXT NOT NULL,
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_by" TEXT,
    PRIMARY KEY ("key")
);

CREATE TABLE IF NOT EXISTS gateway_stripe_customers (
    "user_id" TEXT NOT NULL,
    "stripe_customer_id" TEXT NOT NULL,
    "stripe_subscription_id" TEXT,
    "subscription_status" TEXT,
    "current_period_end" TEXT,
    "cancel_at_period_end" INTEGER NOT NULL DEFAULT 0,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "cycle_reset_at" TEXT,
    PRIMARY KEY ("user_id"),
    UNIQUE (stripe_customer_id)
);

CREATE TABLE IF NOT EXISTS gateway_stripe_events (
    "event_id" TEXT NOT NULL,
    "event_type" TEXT,
    "processed_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY ("event_id")
);

CREATE TABLE IF NOT EXISTS gateway_stripe_price_map (
    "stripe_price_id" TEXT NOT NULL,
    "plan_id" TEXT NOT NULL,
    "interval" TEXT NOT NULL DEFAULT 'month',
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY ("stripe_price_id"),
    CHECK (("interval" IN ('month', 'year'))),
    FOREIGN KEY (plan_id) REFERENCES gateway_plans(id)
);

CREATE TABLE IF NOT EXISTS gateway_usage_events (
    "id" INTEGER PRIMARY KEY AUTOINCREMENT,
    "user_id" TEXT NOT NULL,
    "run_id" TEXT,
    "app_id" TEXT,
    "external_sid" TEXT,
    "provider" TEXT NOT NULL,
    "model" TEXT NOT NULL,
    "kind" TEXT NOT NULL DEFAULT 'completion',
    "prompt_tokens" INTEGER NOT NULL DEFAULT 0,
    "completion_tokens" INTEGER NOT NULL DEFAULT 0,
    "cache_read_tokens" INTEGER NOT NULL DEFAULT 0,
    "cache_write_tokens" INTEGER NOT NULL DEFAULT 0,
    "total_tokens" INTEGER GENERATED ALWAYS AS ((((prompt_tokens + completion_tokens) + cache_read_tokens) + cache_write_tokens)) STORED,
    "latency_ms" INTEGER,
    "cost_breakdown" TEXT NOT NULL DEFAULT '{}',
    "total_cost_usd" REAL NOT NULL DEFAULT 0,
    "error_class" TEXT,
    "created_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "agent_id" TEXT,
    "served_by" TEXT,
    "attempts" INTEGER NOT NULL DEFAULT '1',
    "failover_trail" TEXT,
    "truncated_dropped" INTEGER NOT NULL DEFAULT '0',
    "cache_hit" INTEGER NOT NULL DEFAULT 0,
    "audio_seconds" REAL NOT NULL DEFAULT '0',
    "effective_tokens_total" INTEGER NOT NULL DEFAULT '0',
    "agent_role" TEXT,
    "api_key_id" TEXT,
    "error_code" TEXT,
    "upstream_status" INTEGER,
    "error_detail" TEXT,
    "end_user" TEXT,
    "project_account" TEXT
);

CREATE TABLE IF NOT EXISTS gateway_user_plan_history (
    "id" INTEGER PRIMARY KEY AUTOINCREMENT,
    "user_id" TEXT NOT NULL,
    "from_plan_id" TEXT,
    "to_plan_id" TEXT,
    "changed_by" TEXT,
    "change_kind" TEXT NOT NULL,
    "reason" TEXT,
    "stripe_event_id" TEXT,
    "snapshot" TEXT NOT NULL DEFAULT '{}',
    "changed_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    FOREIGN KEY (from_plan_id) REFERENCES gateway_plans(id) ON DELETE SET NULL,
    FOREIGN KEY (to_plan_id) REFERENCES gateway_plans(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS gateway_user_plans (
    "user_id" TEXT NOT NULL,
    "plan_id" TEXT NOT NULL,
    "override_quota_def" TEXT,
    "assigned_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "updated_at" TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    "stripe_subscription_id" TEXT,
    "period_start_at" TEXT,
    "period_end_at" TEXT,
    "trial_end_at" TEXT,
    "cancel_at_period_end" INTEGER NOT NULL DEFAULT 0,
    "cancelled_at" TEXT,
    "override_reason" TEXT,
    "assigned_by" TEXT,
    "extra_usage_def" TEXT,
    "overage_balance_usd" REAL NOT NULL DEFAULT 0,
    "overage_granted_total_usd" REAL NOT NULL DEFAULT 0,
    PRIMARY KEY ("user_id"),
    FOREIGN KEY (plan_id) REFERENCES gateway_plans(id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS gateway_api_keys_hash_active_idx ON gateway_api_keys (hash) WHERE (revoked_at IS NULL);
CREATE INDEX IF NOT EXISTS gateway_api_keys_user_active_idx ON gateway_api_keys (user_id, created_at DESC) WHERE (revoked_at IS NULL);
CREATE INDEX IF NOT EXISTS gateway_credentials_category_idx ON gateway_credentials (category) WHERE (category IS NOT NULL);
CREATE INDEX IF NOT EXISTS ix_gateway_credentials_provider_status ON gateway_credentials (provider_slug, status);
CREATE INDEX IF NOT EXISTS gateway_global_cost_period_idx ON gateway_global_cost (period, period_start);
CREATE INDEX IF NOT EXISTS gateway_models_kind_idx ON gateway_models (kind);
CREATE INDEX IF NOT EXISTS ix_gateway_models_provider ON gateway_models (provider_slug);
CREATE INDEX IF NOT EXISTS gateway_overage_topups_user_idx ON gateway_overage_topups (user_id);
CREATE INDEX IF NOT EXISTS ix_gateway_plans_is_default ON gateway_plans (is_default);
CREATE INDEX IF NOT EXISTS gateway_product_payments_user ON gateway_product_payments (user_id, product, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_gateway_project_accounts_owner ON gateway_project_accounts (owner_user_id);
CREATE INDEX IF NOT EXISTS gateway_provider_quirks_slug_idx ON gateway_provider_quirks (provider_slug, priority) WHERE (enabled = true);
CREATE INDEX IF NOT EXISTS ix_gateway_quota_blocks_blocked_until ON gateway_quota_blocks (blocked_until);
CREATE INDEX IF NOT EXISTS ix_gateway_quota_counters_reset_at ON gateway_quota_counters (reset_at);
CREATE INDEX IF NOT EXISTS ix_gateway_quota_counters_user_id ON gateway_quota_counters (user_id);
CREATE INDEX IF NOT EXISTS ix_gateway_routes_alias_priority_asc ON gateway_routes (model_alias, priority);
CREATE INDEX IF NOT EXISTS ix_gateway_routes_provider_slug ON gateway_routes (provider_slug);
CREATE INDEX IF NOT EXISTS gateway_stripe_customers_customer_idx ON gateway_stripe_customers (stripe_customer_id);
CREATE INDEX IF NOT EXISTS gateway_stripe_price_map_plan_idx ON gateway_stripe_price_map (plan_id);
CREATE INDEX IF NOT EXISTS idx_gateway_usage_events_project ON gateway_usage_events (project_account, created_at) WHERE (project_account IS NOT NULL);
CREATE INDEX IF NOT EXISTS idx_gue_user_created ON gateway_usage_events (user_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS ix_gateway_usage_events_agent_id ON gateway_usage_events (agent_id, created_at) WHERE (agent_id IS NOT NULL);
CREATE INDEX IF NOT EXISTS ix_gateway_usage_events_app ON gateway_usage_events (app_id, created_at) WHERE (app_id IS NOT NULL);
CREATE INDEX IF NOT EXISTS ix_gateway_usage_events_cache_hit ON gateway_usage_events (created_at, user_id) WHERE (cache_hit = true);
CREATE INDEX IF NOT EXISTS ix_gateway_usage_events_model_created ON gateway_usage_events (model, created_at);
CREATE INDEX IF NOT EXISTS ix_gateway_usage_events_provider_created ON gateway_usage_events (provider, created_at);
CREATE INDEX IF NOT EXISTS ix_gateway_usage_events_run ON gateway_usage_events (run_id) WHERE (run_id IS NOT NULL);
CREATE INDEX IF NOT EXISTS ix_gateway_usage_events_session ON gateway_usage_events (external_sid, created_at) WHERE (external_sid IS NOT NULL);
CREATE INDEX IF NOT EXISTS ix_gateway_user_plan_history_changed_at ON gateway_user_plan_history (changed_at);
CREATE INDEX IF NOT EXISTS ix_gateway_user_plan_history_user_changed ON gateway_user_plan_history (user_id, changed_at);
CREATE INDEX IF NOT EXISTS ix_gateway_user_plan_history_user_id ON gateway_user_plan_history (user_id);
CREATE INDEX IF NOT EXISTS ix_gateway_user_plans_plan_id ON gateway_user_plans (plan_id);

CREATE TRIGGER IF NOT EXISTS trg_gateway_usage_events_cost_insert AFTER INSERT ON gateway_usage_events
WHEN NEW.cost_breakdown IS NOT NULL
BEGIN
    UPDATE gateway_usage_events SET total_cost_usd = COALESCE((
        SELECT SUM(CAST(json_extract(value, '$.total_usd') AS REAL)) FROM json_each(NEW.cost_breakdown)
        WHERE json_type(value) = 'object' AND json_extract(value, '$.total_usd') IS NOT NULL), 0)
    WHERE id = NEW.id;
END;

CREATE TRIGGER IF NOT EXISTS trg_gateway_usage_events_cost_update AFTER UPDATE OF cost_breakdown ON gateway_usage_events
BEGIN
    UPDATE gateway_usage_events SET total_cost_usd = COALESCE((
        SELECT SUM(CAST(json_extract(value, '$.total_usd') AS REAL)) FROM json_each(NEW.cost_breakdown)
        WHERE json_type(value) = 'object' AND json_extract(value, '$.total_usd') IS NOT NULL), 0)
    WHERE id = NEW.id;
END;

