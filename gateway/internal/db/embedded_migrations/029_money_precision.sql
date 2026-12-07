-- 029_money_precision.sql
--
-- Money is kept to 12 decimals. A call's cost was rounded to the millionth
-- of a dollar (numeric(14,6)), which is up to tens of percent of a short
-- call, and model prices per 1k tokens to 6 decimals, a 0.001 USD per
-- million step that some published prices fall between. Project balances,
-- debited by such costs, drifted the same way.
--
-- Views reading a widened column are saved, dropped and recreated as they
-- were. Idempotent: a column already at scale 12 is left alone.

DO $money$
DECLARE
    target record;
    dep record;
    saved text[] := '{}';
    names text[] := '{}';
    i int;
BEGIN
    FOR target IN
        SELECT c.table_name, c.column_name, t.precision, t.scale
        FROM (VALUES
            ('gateway_models', 'cost_per_1k_input_tokens', 18, 12),
            ('gateway_models', 'cost_per_1k_output_tokens', 18, 12),
            ('gateway_models', 'cost_per_1k_cache_read_tokens', 18, 12),
            ('gateway_models', 'cost_per_1k_cache_write_tokens', 18, 12),
            ('gateway_models', 'cost_per_minute_audio', 18, 12),
            ('gateway_usage_events', 'total_cost_usd', 22, 12),
            ('gateway_usage_events', 'upstream_cost_usd', 22, 12),
            ('gateway_project_accounts', 'balance_usd', 22, 12),
            ('gateway_project_accounts', 'granted_total_usd', 22, 12)
        ) AS t(table_name, column_name, precision, scale)
        JOIN information_schema.columns c
          ON c.table_schema = current_schema() AND c.table_name = t.table_name AND c.column_name = t.column_name
        WHERE c.data_type <> 'numeric' OR c.numeric_scale IS DISTINCT FROM t.scale
    LOOP
        FOR dep IN
            SELECT DISTINCT v.view_schema, v.view_name
            FROM information_schema.view_column_usage v
            WHERE v.table_name = target.table_name AND v.column_name = target.column_name
              AND v.view_schema = current_schema()
        LOOP
            IF NOT (dep.view_name = ANY (names)) THEN
                names := names || dep.view_name::text;
                saved := saved || format('CREATE OR REPLACE VIEW %I.%I AS %s', dep.view_schema, dep.view_name,
                                         pg_get_viewdef(format('%I.%I', dep.view_schema, dep.view_name)::regclass, true));
                EXECUTE format('DROP VIEW %I.%I', dep.view_schema, dep.view_name);
            END IF;
        END LOOP;
        EXECUTE format('ALTER TABLE %I ALTER COLUMN %I TYPE numeric(%s,%s)', target.table_name, target.column_name,
                       target.precision, target.scale);
    END LOOP;
    FOR i IN 1 .. coalesce(array_length(saved, 1), 0) LOOP
        EXECUTE saved[i];
    END LOOP;
END
$money$;
