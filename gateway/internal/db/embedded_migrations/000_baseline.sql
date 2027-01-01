-- 000_baseline.sql
--
-- The gateway's own tables, as production has them. On a database that
-- already has gateway_credentials this file does nothing; on a new one it
-- creates everything the later migrations build on.

DO $fns$
BEGIN
IF to_regprocedure('public.gateway_create_usage_partition(date)') IS NULL THEN
EXECUTE $fn$CREATE FUNCTION public.gateway_create_usage_partition(target_month date) RETURNS void
    LANGUAGE plpgsql
    AS $$
    DECLARE
        partition_name TEXT;
        from_date TIMESTAMPTZ;
        to_date TIMESTAMPTZ;
    BEGIN
        partition_name := 'gateway_usage_events_'
            || to_char(target_month, 'YYYY_MM');
        from_date := date_trunc('month', target_month)::TIMESTAMPTZ;
        to_date := (date_trunc('month', target_month)
                    + INTERVAL '1 month')::TIMESTAMPTZ;

        IF NOT EXISTS (
            SELECT 1 FROM pg_class WHERE relname = partition_name
        ) THEN
            EXECUTE format(
                'CREATE TABLE %I PARTITION OF gateway_usage_events '
                'FOR VALUES FROM (%L) TO (%L)',
                partition_name, from_date, to_date
            );
            EXECUTE format(
                'CREATE INDEX %I ON %I (user_id, created_at)',
                'ix_' || partition_name || '_user_created',
                partition_name
            );
            EXECUTE format(
                'CREATE INDEX %I ON %I (run_id) WHERE run_id IS NOT NULL',
                'ix_' || partition_name || '_run',
                partition_name
            );
        END IF;
    END;
    $$$fn$;
END IF;
END
$fns$;

DO $fns$
BEGIN
IF to_regprocedure('public.gateway_usage_events_recompute_cost()') IS NULL THEN
EXECUTE $fn$CREATE FUNCTION public.gateway_usage_events_recompute_cost() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
    BEGIN
        NEW.total_cost_usd := COALESCE(
            (
                SELECT SUM((value->>'total_usd')::NUMERIC)
                FROM jsonb_each(NEW.cost_breakdown)
                WHERE jsonb_typeof(value) = 'object'
                  AND value ? 'total_usd'
            ),
            0
        );
        RETURN NEW;
    END;
    $$;


SET default_tablespace = '';

SET default_table_access_method = heap$fn$;
END IF;
END
$fns$;

DO $baseline$
BEGIN
IF to_regclass('public.gateway_credentials') IS NOT NULL THEN
    RETURN;
END IF;
CREATE TABLE public.gateway_credentials (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    provider_slug character varying(64) NOT NULL,
    label character varying(128) NOT NULL,
    encrypted_value bytea NOT NULL,
    cipher_version smallint DEFAULT 1 NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    last_used_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by character varying(64),
    live_pool boolean DEFAULT true NOT NULL,
    category text
);

CREATE TABLE public.gateway_models (
    alias character varying(128) NOT NULL,
    provider_slug character varying(64) NOT NULL,
    real_model_id text NOT NULL,
    cost_per_1k_input_tokens numeric(12,6) DEFAULT 0 NOT NULL,
    cost_per_1k_output_tokens numeric(12,6) DEFAULT 0 NOT NULL,
    max_context_tokens integer,
    is_custom boolean DEFAULT false NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    archived_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    cost_per_1k_cache_read_tokens numeric(12,6) DEFAULT '0'::numeric NOT NULL,
    cost_per_1k_cache_write_tokens numeric(12,6) DEFAULT '0'::numeric NOT NULL,
    cost_per_minute_audio numeric(12,6) DEFAULT '0'::numeric NOT NULL,
    token_multiplier numeric(8,4) DEFAULT 1.0 NOT NULL,
    kind text DEFAULT 'chat'::text NOT NULL,
    max_output_tokens integer,
    description text,
    supports_reasoning boolean DEFAULT false NOT NULL,
    reasoning_type text,
    reasoning_levels jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT gateway_models_kind_check CHECK ((kind = ANY (ARRAY['chat'::text, 'audio'::text, 'image'::text, 'video'::text, 'realtime'::text, 'embedding'::text, 'decision'::text])))
);

CREATE TABLE public.gateway_plans (
    id character varying(64) NOT NULL,
    name character varying(128) NOT NULL,
    description character varying(512),
    is_default boolean DEFAULT false NOT NULL,
    quota_def jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    monthly_price_cents bigint DEFAULT 0 NOT NULL,
    annual_price_cents bigint DEFAULT 0 NOT NULL,
    currency character varying(3) DEFAULT 'USD'::character varying NOT NULL,
    stripe_price_id_monthly character varying(128),
    stripe_price_id_annual character varying(128),
    icon character varying(64),
    color character varying(16),
    badge character varying(32),
    sort_order integer DEFAULT 100 NOT NULL,
    archived_at timestamp with time zone,
    visibility character varying(16) DEFAULT 'public'::character varying NOT NULL,
    allowed_categories text[]
);

CREATE TABLE public.gateway_providers (
    slug character varying(64) NOT NULL,
    name character varying(128) NOT NULL,
    base_url text,
    compat character varying(32) DEFAULT 'openai'::character varying NOT NULL,
    env_var character varying(64),
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    archived_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    auth_type character varying(32) DEFAULT 'api_key'::character varying NOT NULL,
    auth_schema jsonb DEFAULT '[]'::jsonb NOT NULL
);

CREATE TABLE public.gateway_quota_blocks (
    user_id character varying(64) NOT NULL,
    blocked_until timestamp with time zone NOT NULL,
    reason character varying(256) NOT NULL,
    metric character varying(32) NOT NULL,
    "window" character varying(32) NOT NULL,
    limit_value double precision NOT NULL,
    actual_value double precision NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    triggered_by_run_id character varying(64),
    notify_after_at timestamp with time zone,
    cleared_at timestamp with time zone,
    cleared_by character varying(64)
);

CREATE TABLE public.gateway_quota_counters (
    id bigint NOT NULL,
    user_id character varying(64) NOT NULL,
    metric character varying(32) NOT NULL,
    window_key character varying(64) NOT NULL,
    value double precision DEFAULT '0'::double precision NOT NULL,
    reset_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE public.gateway_routes (
    model_alias character varying(128) NOT NULL,
    credential_id uuid NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    priority integer DEFAULT 0 NOT NULL,
    provider_slug character varying(64) NOT NULL,
    real_model_id text NOT NULL,
    compat character varying(32) NOT NULL,
    base_url text,
    dispatch_headers jsonb DEFAULT '{}'::jsonb NOT NULL
);

CREATE TABLE public.gateway_runtime_settings (
    key character varying(128) NOT NULL,
    value jsonb NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by character varying(64)
);

CREATE TABLE public.gateway_usage_events (
    id bigint NOT NULL,
    user_id character varying(64) NOT NULL,
    run_id character varying(64),
    app_id character varying(255),
    external_sid character varying(255),
    provider character varying(64) NOT NULL,
    model character varying(128) NOT NULL,
    kind character varying(16) DEFAULT 'completion'::character varying NOT NULL,
    prompt_tokens bigint DEFAULT 0 NOT NULL,
    completion_tokens bigint DEFAULT 0 NOT NULL,
    cache_read_tokens bigint DEFAULT 0 NOT NULL,
    cache_write_tokens bigint DEFAULT 0 NOT NULL,
    total_tokens bigint GENERATED ALWAYS AS ((((prompt_tokens + completion_tokens) + cache_read_tokens) + cache_write_tokens)) STORED,
    latency_ms bigint,
    cost_breakdown jsonb DEFAULT '{}'::jsonb NOT NULL,
    total_cost_usd numeric(14,6) DEFAULT 0 NOT NULL,
    error_class character varying(64),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    agent_id character varying(64),
    served_by text,
    attempts smallint DEFAULT '1'::smallint NOT NULL,
    failover_trail jsonb,
    truncated_dropped smallint DEFAULT '0'::smallint NOT NULL,
    cache_hit boolean DEFAULT false NOT NULL,
    audio_seconds numeric(10,2) DEFAULT '0'::numeric NOT NULL,
    effective_tokens_total bigint DEFAULT '0'::bigint NOT NULL,
    agent_role text,
    api_key_id uuid,
    error_code text,
    upstream_status integer,
    error_detail text,
    end_user text,
    project_account text
)
PARTITION BY RANGE (created_at);

CREATE TABLE public.gateway_user_plan_history (
    id bigint NOT NULL,
    user_id character varying(64) NOT NULL,
    from_plan_id character varying(64),
    to_plan_id character varying(64),
    changed_by character varying(64),
    change_kind character varying(16) NOT NULL,
    reason character varying(512),
    stripe_event_id character varying(128),
    snapshot jsonb DEFAULT '{}'::jsonb NOT NULL,
    changed_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE public.gateway_user_plans (
    user_id character varying(64) NOT NULL,
    plan_id character varying(64) NOT NULL,
    override_quota_def jsonb,
    assigned_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    stripe_subscription_id character varying(128),
    period_start_at timestamp with time zone,
    period_end_at timestamp with time zone,
    trial_end_at timestamp with time zone,
    cancel_at_period_end boolean DEFAULT false NOT NULL,
    cancelled_at timestamp with time zone,
    override_reason character varying(256),
    assigned_by character varying(64),
    extra_usage_def jsonb,
    overage_balance_usd numeric DEFAULT 0 NOT NULL,
    overage_granted_total_usd numeric DEFAULT 0 NOT NULL
);


CREATE SEQUENCE public.gateway_quota_counters_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER TABLE public.gateway_usage_events ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.gateway_usage_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
    CYCLE
);

ALTER TABLE public.gateway_user_plan_history ALTER COLUMN id ADD GENERATED BY DEFAULT AS IDENTITY (
    SEQUENCE NAME public.gateway_user_plan_history_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);


ALTER TABLE ONLY public.gateway_quota_counters ALTER COLUMN id SET DEFAULT nextval('public.gateway_quota_counters_id_seq'::regclass);

ALTER TABLE ONLY public.gateway_credentials
    ADD CONSTRAINT gateway_credentials_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.gateway_credentials
    ADD CONSTRAINT gateway_credentials_provider_slug_label_key UNIQUE (provider_slug, label);

ALTER TABLE ONLY public.gateway_models
    ADD CONSTRAINT gateway_models_pkey PRIMARY KEY (alias);

ALTER TABLE ONLY public.gateway_plans
    ADD CONSTRAINT gateway_plans_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.gateway_providers
    ADD CONSTRAINT gateway_providers_pkey PRIMARY KEY (slug);

ALTER TABLE ONLY public.gateway_quota_blocks
    ADD CONSTRAINT gateway_quota_blocks_pkey PRIMARY KEY (user_id);

ALTER TABLE ONLY public.gateway_quota_counters
    ADD CONSTRAINT gateway_quota_counters_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.gateway_routes
    ADD CONSTRAINT gateway_routes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.gateway_runtime_settings
    ADD CONSTRAINT gateway_runtime_settings_pkey PRIMARY KEY (key);

ALTER TABLE ONLY public.gateway_usage_events
    ADD CONSTRAINT gateway_usage_events_pkey PRIMARY KEY (id, created_at);

ALTER TABLE ONLY public.gateway_user_plan_history
    ADD CONSTRAINT gateway_user_plan_history_pkey PRIMARY KEY (id);

ALTER TABLE ONLY public.gateway_user_plans
    ADD CONSTRAINT gateway_user_plans_pkey PRIMARY KEY (user_id);

ALTER TABLE ONLY public.gateway_routes
    ADD CONSTRAINT uq_gateway_routes_alias_cred UNIQUE (model_alias, credential_id);

ALTER TABLE ONLY public.gateway_quota_counters
    ADD CONSTRAINT uq_quota_counter_user_metric_window UNIQUE (user_id, metric, window_key);

CREATE INDEX gateway_credentials_category_idx ON public.gateway_credentials USING btree (category) WHERE (category IS NOT NULL);

CREATE INDEX gateway_models_kind_idx ON public.gateway_models USING btree (kind);

CREATE INDEX ix_gateway_usage_events_agent_id ON public.gateway_usage_events USING btree (agent_id, created_at) WHERE (agent_id IS NOT NULL);

CREATE INDEX ix_gateway_usage_events_app ON public.gateway_usage_events USING btree (app_id, created_at) WHERE (app_id IS NOT NULL);

CREATE INDEX ix_gateway_usage_events_cache_hit ON public.gateway_usage_events USING btree (created_at, user_id) WHERE (cache_hit = true);

CREATE INDEX ix_gateway_usage_events_session ON public.gateway_usage_events USING btree (external_sid, created_at) WHERE (external_sid IS NOT NULL);

CREATE INDEX ix_gateway_usage_events_model_created ON public.gateway_usage_events USING btree (model, created_at);

CREATE INDEX idx_gateway_usage_events_project ON public.gateway_usage_events USING btree (project_account, created_at) WHERE (project_account IS NOT NULL);

CREATE INDEX ix_gateway_usage_events_provider_created ON public.gateway_usage_events USING btree (provider, created_at);

CREATE INDEX idx_gue_user_created ON public.gateway_usage_events USING btree (user_id, created_at DESC, id DESC);

CREATE INDEX ix_gateway_credentials_provider_status ON public.gateway_credentials USING btree (provider_slug, status);

CREATE INDEX ix_gateway_models_provider ON public.gateway_models USING btree (provider_slug);

CREATE INDEX ix_gateway_plans_is_default ON public.gateway_plans USING btree (is_default);

CREATE INDEX ix_gateway_quota_blocks_blocked_until ON public.gateway_quota_blocks USING btree (blocked_until);

CREATE INDEX ix_gateway_quota_counters_reset_at ON public.gateway_quota_counters USING btree (reset_at);

CREATE INDEX ix_gateway_quota_counters_user_id ON public.gateway_quota_counters USING btree (user_id);

CREATE INDEX ix_gateway_routes_alias_priority_asc ON public.gateway_routes USING btree (model_alias, priority);

CREATE INDEX ix_gateway_routes_provider_slug ON public.gateway_routes USING btree (provider_slug);

CREATE INDEX ix_gateway_usage_events_run ON public.gateway_usage_events USING btree (run_id) WHERE (run_id IS NOT NULL);

CREATE INDEX ix_gateway_user_plan_history_changed_at ON public.gateway_user_plan_history USING btree (changed_at);

CREATE INDEX ix_gateway_user_plan_history_user_changed ON public.gateway_user_plan_history USING btree (user_id, changed_at);

CREATE INDEX ix_gateway_user_plan_history_user_id ON public.gateway_user_plan_history USING btree (user_id);

CREATE INDEX ix_gateway_user_plans_plan_id ON public.gateway_user_plans USING btree (plan_id);


ALTER TABLE ONLY public.gateway_credentials
    ADD CONSTRAINT gateway_credentials_provider_slug_fkey FOREIGN KEY (provider_slug) REFERENCES public.gateway_providers(slug) ON DELETE CASCADE;

ALTER TABLE ONLY public.gateway_models
    ADD CONSTRAINT gateway_models_provider_slug_fkey FOREIGN KEY (provider_slug) REFERENCES public.gateway_providers(slug) ON DELETE RESTRICT;

ALTER TABLE ONLY public.gateway_routes
    ADD CONSTRAINT gateway_routes_credential_id_fkey FOREIGN KEY (credential_id) REFERENCES public.gateway_credentials(id) ON DELETE RESTRICT;

ALTER TABLE ONLY public.gateway_routes
    ADD CONSTRAINT gateway_routes_model_alias_fkey FOREIGN KEY (model_alias) REFERENCES public.gateway_models(alias) ON DELETE CASCADE;

ALTER TABLE ONLY public.gateway_routes
    ADD CONSTRAINT gateway_routes_provider_fk FOREIGN KEY (provider_slug) REFERENCES public.gateway_providers(slug) ON DELETE RESTRICT;

ALTER TABLE ONLY public.gateway_user_plan_history
    ADD CONSTRAINT gateway_user_plan_history_from_plan_id_fkey FOREIGN KEY (from_plan_id) REFERENCES public.gateway_plans(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.gateway_user_plan_history
    ADD CONSTRAINT gateway_user_plan_history_to_plan_id_fkey FOREIGN KEY (to_plan_id) REFERENCES public.gateway_plans(id) ON DELETE SET NULL;

ALTER TABLE ONLY public.gateway_user_plans
    ADD CONSTRAINT gateway_user_plans_plan_id_fkey FOREIGN KEY (plan_id) REFERENCES public.gateway_plans(id) ON DELETE RESTRICT;

CREATE TRIGGER trg_gateway_usage_events_recompute_cost BEFORE INSERT OR UPDATE OF cost_breakdown ON public.gateway_usage_events FOR EACH ROW EXECUTE FUNCTION public.gateway_usage_events_recompute_cost();

PERFORM gateway_create_usage_partition((date_trunc('month', NOW()) + make_interval(months => m))::date) FROM generate_series(-1, 2) AS m;
END
$baseline$;
