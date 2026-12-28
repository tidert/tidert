use std::collections::{BTreeMap, BTreeSet};

use serde_json::{json, Map, Value};

use super::Stack;

pub const ENDPOINTS: &[(&str, &str)] = &[
    ("providers", "/admin/providers"),
    ("credentials", "/admin/credentials"),
    ("tiers", "/admin/credential-categories"),
    ("models", "/admin/models"),
    ("routes", "/admin/routes"),
    ("plans", "/admin/quota/plans"),
    ("cost_cap", "/admin/cost-cap"),
    ("settings", "/admin/settings/runtime"),
];

#[derive(Debug, Default, Clone)]
pub struct Snapshot {
    pub providers: Vec<Value>,
    pub credentials: Vec<Value>,
    pub tiers: Vec<Value>,
    pub models: Vec<Value>,
    pub routes: Vec<Value>,
    pub plans: Vec<Value>,
    pub cost_cap: Value,
    pub settings: Value,
}

impl Snapshot {
    pub fn set(&mut self, part: &str, body: Value) {
        match part {
            "providers" => self.providers = rows(body),
            "credentials" => self.credentials = rows(body),
            "tiers" => self.tiers = rows(body),
            "models" => self.models = rows(body),
            "routes" => self.routes = rows(body),
            "plans" => self.plans = rows(body),
            "cost_cap" => self.cost_cap = body,
            "settings" => self.settings = body,
            _ => {}
        }
    }
}

fn rows(body: Value) -> Vec<Value> {
    match body {
        Value::Array(items) => items,
        Value::Object(mut map) => {
            for key in ["rows", "items", "data"] {
                if let Some(Value::Array(items)) = map.remove(key) {
                    return items;
                }
            }
            Vec::new()
        }
        _ => Vec::new(),
    }
}

pub const PROVIDER_FIELDS: &[&str] = &[
    "slug",
    "name",
    "base_url",
    "compat",
    "env_var",
    "auth_type",
    "auth_schema",
    "metadata",
];
const PROVIDER_STATE: &[&str] = &[
    "archived_at",
    "configured",
    "created_at",
    "updated_at",
    "credential_count",
];

const CREDENTIAL_STATE: &[&str] = &[
    "id",
    "provider_slug",
    "label",
    "category",
    "created_at",
    "created_by",
    "last_used_at",
    "masked_value",
    "masked_fields",
    "status",
    "live_pool",
];

pub const TIER_FIELDS: &[&str] = &[
    "slug",
    "name",
    "description",
    "display_order",
    "fails_before_block",
    "default_cooldown_s",
    "max_attempts",
    "auto_race",
    "first_token_timeout_ms",
    "response_timeout_ms",
    "race_after_ms",
    "max_inflight",
    "auth_block_s",
    "out_of_credit_block_s",
];
const TIER_STATE: &[&str] = &[
    "created_at",
    "updated_at",
    "credential_count",
    "model_count",
    "plan_count",
];

pub const MODEL_FIELDS: &[&str] = &[
    "alias",
    "provider_slug",
    "real_model_id",
    "cost_per_1k_input_tokens",
    "cost_per_1k_output_tokens",
    "cost_per_1k_cache_read_tokens",
    "cost_per_1k_cache_write_tokens",
    "cost_per_minute_audio",
    "token_multiplier",
    "pricing_source",
    "markup_percent",
    "price_tiers",
    "cost_per_web_search",
    "cost_per_image",
    "max_context_tokens",
    "max_output_tokens",
    "is_custom",
    "metadata",
    "kind",
    "description",
    "supports_reasoning",
    "reasoning_type",
    "reasoning_levels",
];
const MODEL_STATE: &[&str] = &["archived_at", "created_at", "updated_at"];

const ROUTE_STATE: &[&str] = &[
    "id",
    "model_alias",
    "credential_id",
    "credential_label",
    "credential_provider_slug",
    "provider_slug",
    "real_model_id",
    "compat",
    "base_url",
    "dispatch_headers",
    "priority",
    "consecutive_failures",
    "is_blocked",
    "last_error",
    "updated_at",
    "blocked_until",
    "last_used_at",
];

pub const PLAN_FIELDS: &[&str] = &[
    "id",
    "name",
    "description",
    "is_default",
    "quota_def",
    "allowed_categories",
];
const PLAN_STATE: &[&str] = &["created_at", "updated_at"];

const COST_CAP_STATE: &[&str] = &[
    "cap_usd",
    "period",
    "enforcement_on",
    "period_start",
    "spent_usd",
    "used_percent",
    "would_block_next",
];

pub fn build(snapshot: &Snapshot, stack: &mut Stack) {
    let mut provider_compat = BTreeMap::new();
    for p in &snapshot.providers {
        if p.get("archived_at").is_some_and(|v| !v.is_null()) {
            continue;
        }
        let Some(slug) = text(p, "slug") else {
            continue;
        };
        warn_unknown(stack, "providers", p, PROVIDER_FIELDS, PROVIDER_STATE);
        let mut body = pick(p, PROVIDER_FIELDS);
        if let Some(url) = text(p, "base_url") {
            body.insert(
                "base_url".into(),
                Value::String(stack.environment_url(&format!("{slug}_base_url"), &url)),
            );
        }
        if let Some(compat) = text(p, "compat") {
            provider_compat.insert(slug.clone(), compat);
        }
        stack.put("providers", &slug, Value::Object(body));
    }

    let mut credential_names = BTreeMap::new();
    let mut active = BTreeSet::new();
    let mut bases: BTreeMap<String, usize> = BTreeMap::new();
    for c in &snapshot.credentials {
        if let (Some(provider), Some(label)) = (text(c, "provider_slug"), text(c, "label")) {
            if text(c, "status").as_deref().unwrap_or("active") == "active" {
                *bases
                    .entry(secret_name(&format!("{provider}_{label}")))
                    .or_default() += 1;
            }
        }
    }
    for c in &snapshot.credentials {
        let (Some(provider), Some(label)) = (text(c, "provider_slug"), text(c, "label")) else {
            continue;
        };
        let name = format!("{provider}.{label}");
        if let Some(id) = text(c, "id") {
            credential_names.insert(id, name.clone());
        }
        if text(c, "status").as_deref().unwrap_or("active") != "active" {
            stack.note(format!("credential {name} is not active and is left out"));
            continue;
        }
        warn_unknown(stack, "credentials", c, &[], CREDENTIAL_STATE);
        active.insert(name.clone());
        let mut body = Map::new();
        body.insert("provider_slug".into(), json!(provider));
        body.insert("label".into(), json!(label));
        if let Some(category) = text(c, "category") {
            body.insert("category".into(), json!(category));
        }
        if c.get("live_pool") == Some(&json!(false)) {
            body.insert("live_pool".into(), json!(false));
        }
        let fields: BTreeSet<String> = c
            .get("masked_fields")
            .and_then(Value::as_object)
            .map(|m| m.keys().cloned().collect())
            .unwrap_or_default();
        let mut base = secret_name(&format!("{provider}_{label}"));
        if bases.get(&base).copied().unwrap_or(0) > 1 {
            base = format!("{base}_{}", short_hash(&name));
        }
        if fields.is_empty() || (fields.len() == 1 && fields.contains("value")) {
            body.insert(
                "raw_value".into(),
                json!(stack.secret(&format!("{base}_KEY"))),
            );
        } else {
            let mut data = Map::new();
            for field in fields {
                data.insert(
                    field.clone(),
                    json!(stack.secret(&format!("{base}_{}", secret_name(&field)))),
                );
            }
            body.insert("secret_data".into(), Value::Object(data));
        }
        stack.put("credentials", &name, Value::Object(body));
    }

    for t in &snapshot.tiers {
        let Some(slug) = text(t, "slug") else {
            continue;
        };
        warn_unknown(stack, "tiers", t, TIER_FIELDS, TIER_STATE);
        stack.put("tiers", &slug, Value::Object(pick(t, TIER_FIELDS)));
    }

    let mut routes_by_model: BTreeMap<String, Vec<Value>> = BTreeMap::new();
    for r in &snapshot.routes {
        let Some(alias) = text(r, "model_alias") else {
            continue;
        };
        warn_unknown(stack, "routes", r, &[], ROUTE_STATE);
        let credential = text(r, "credential_id")
            .and_then(|id| credential_names.get(&id).cloned())
            .or_else(|| {
                match (
                    text(r, "credential_provider_slug"),
                    text(r, "credential_label"),
                ) {
                    (Some(p), Some(l)) => Some(format!("{p}.{l}")),
                    _ => None,
                }
            });
        let Some(credential) = credential else {
            stack.note(format!(
                "a route of model {alias} points at no known credential and is left out"
            ));
            continue;
        };
        if !active.contains(&credential) {
            stack.note(format!(
                "the route of model {alias} via {credential} is left out: its key is not active"
            ));
            continue;
        }
        let mut body = Map::new();
        body.insert("credential".into(), json!(credential));
        if let Some(p) = r.get("priority").filter(|v| !v.is_null()) {
            body.insert("priority".into(), p.clone());
        }
        if let Some(real) = text(r, "real_model_id") {
            body.insert("real_model_id".into(), json!(real));
        }
        let provider = credential.split('.').next().unwrap_or_default().to_string();
        if let Some(compat) = text(r, "compat") {
            if provider_compat.get(&provider) != Some(&compat) {
                body.insert("compat".into(), json!(compat));
            }
        }
        if let Some(url) = text(r, "base_url") {
            let var = format!("{alias}_{credential}_base_url");
            body.insert("base_url".into(), json!(stack.environment_url(&var, &url)));
        }
        if let Some(headers) = r
            .get("dispatch_headers")
            .and_then(Value::as_object)
            .filter(|m| !m.is_empty())
        {
            let mut hidden = Map::new();
            for header in headers.keys() {
                let var = stack.secret_for(
                    &secret_name(&format!("{alias}_{credential}_{header}")),
                    &format!("{alias} {credential} {header}"),
                );
                hidden.insert(header.clone(), json!(var));
            }
            body.insert("dispatch_headers".into(), Value::Object(hidden));
        }
        routes_by_model
            .entry(alias)
            .or_default()
            .push(Value::Object(body));
    }

    let mut model_aliases = BTreeSet::new();
    for m in &snapshot.models {
        if m.get("archived_at").is_some_and(|v| !v.is_null()) {
            continue;
        }
        let Some(alias) = text(m, "alias") else {
            continue;
        };
        warn_unknown(stack, "models", m, MODEL_FIELDS, MODEL_STATE);
        let mut body = pick(m, MODEL_FIELDS);
        if let Some(mut routes) = routes_by_model.remove(&alias) {
            routes.sort_by_key(route_key);
            body.insert("routes".into(), Value::Array(routes));
        }
        model_aliases.insert(alias.clone());
        stack.put("models", &alias, Value::Object(body));
    }
    for alias in routes_by_model.keys() {
        stack.note(format!(
            "routes of model {alias} are left out: the model is archived or missing"
        ));
    }

    for p in &snapshot.plans {
        let Some(id) = text(p, "id") else { continue };
        warn_unknown(stack, "plans", p, PLAN_FIELDS, PLAN_STATE);
        stack.put("plans", &id, Value::Object(pick(p, PLAN_FIELDS)));
    }

    let mut gateway = Map::new();
    if snapshot.cost_cap.is_object() {
        warn_unknown(stack, "cost_cap", &snapshot.cost_cap, &[], COST_CAP_STATE);
        let cap = snapshot
            .cost_cap
            .get("cap_usd")
            .filter(|v| v.as_f64().is_some_and(|c| c > 0.0));
        if let Some(cap) = cap {
            let mut body = Map::new();
            body.insert("cap_usd".into(), cap.clone());
            if let Some(period) = text(&snapshot.cost_cap, "period") {
                body.insert("period".into(), json!(period));
            }
            gateway.insert("cost_cap".into(), Value::Object(body));
        }
    }
    let mut settings = Map::new();
    for flag in snapshot
        .settings
        .get("flags")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
    {
        if flag.get("editable").and_then(Value::as_bool) != Some(true) {
            continue;
        }
        if let (Some(key), Some(value)) = (text(flag, "key"), flag.get("value")) {
            settings.insert(key, value.clone());
        }
    }
    if !settings.is_empty() {
        gateway.insert("settings".into(), Value::Object(settings));
    }
    if !gateway.is_empty() {
        stack.put_single("gateway", Value::Object(gateway));
    }
}

fn route_key(route: &Value) -> (i64, String) {
    (
        route.get("priority").and_then(Value::as_i64).unwrap_or(0),
        text(route, "credential").unwrap_or_default(),
    )
}

fn text(v: &Value, key: &str) -> Option<String> {
    v.get(key)
        .and_then(Value::as_str)
        .map(str::to_string)
        .filter(|s| !s.is_empty())
}

fn is_present(v: &Value) -> bool {
    match v {
        Value::Null => false,
        Value::String(s) => !s.is_empty(),
        Value::Array(a) => !a.is_empty(),
        Value::Object(o) => !o.is_empty(),
        _ => true,
    }
}

fn pick(v: &Value, fields: &[&str]) -> Map<String, Value> {
    let mut out = Map::new();
    for field in fields {
        if let Some(value) = v.get(*field).filter(|x| is_present(x)) {
            out.insert((*field).to_string(), value.clone());
        }
    }
    out
}

fn warn_unknown(stack: &mut Stack, kind: &str, v: &Value, fields: &[&str], state: &[&str]) {
    let Some(map) = v.as_object() else { return };
    for key in map.keys() {
        if !fields.contains(&key.as_str()) && !state.contains(&key.as_str()) {
            stack.unknown_field(kind, key);
        }
    }
}

fn short_hash(s: &str) -> String {
    crate::crypto::sha256_hex(s.as_bytes())[..6].to_uppercase()
}

pub fn secret_name(raw: &str) -> String {
    let mut out = String::new();
    for c in raw.chars() {
        if c.is_ascii_alphanumeric() {
            out.push(c.to_ascii_uppercase());
        } else if !out.ends_with('_') {
            out.push('_');
        }
    }
    out.trim_matches('_').to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn demo() -> Snapshot {
        let mut s = Snapshot::default();
        s.set("providers", json!({"count": 2, "rows": [
            {"slug": "openai", "name": "OpenAI", "base_url": "https://api.openai.com/v1", "compat": "openai", "auth_type": "api_key", "auth_schema": [], "env_var": null, "metadata": {}, "archived_at": null, "configured": true, "created_at": "x", "updated_at": "x", "credential_count": 2},
            {"slug": "ollama", "name": "Ollama", "base_url": "http://127.0.0.1:11434/v1", "compat": "openai", "auth_type": "api_key", "archived_at": null},
            {"slug": "old", "name": "Old", "archived_at": "2026-01-01T00:00:00Z"}
        ]}));
        s.set("credentials", json!({"rows": [
            {"id": "c1", "provider_slug": "openai", "label": "production", "category": "pro", "status": "active", "masked_value": "***", "masked_fields": {"value": "***"}, "live_pool": true, "created_at": "x", "created_by": "admin", "last_used_at": null},
            {"id": "c2", "provider_slug": "openai", "label": "backup", "category": "free", "status": "active", "masked_fields": {"value": "***"}},
            {"id": "c3", "provider_slug": "openai", "label": "revoked", "status": "disabled"}
        ]}));
        s.set("tiers", json!({"rows": [{"slug": "pro", "name": "Pro tier", "max_attempts": 3, "auto_race": false, "created_at": "x"}]}));
        s.set("models", json!({"rows": [
            {"alias": "gpt-5", "provider_slug": "openai", "real_model_id": "gpt-5", "kind": "chat", "cost_per_1k_input_tokens": 0.00125, "pricing_source": "auto", "metadata": {}, "price_tiers": [], "markup_percent": null, "archived_at": null, "created_at": "x", "updated_at": "x", "brand_new_field": 1}
        ]}));
        s.set("routes", json!({"rows": [
            {"id": "r1", "model_alias": "gpt-5", "credential_id": "c1", "priority": 1, "provider_slug": "openai", "compat": "openai", "real_model_id": "gpt-5", "base_url": null, "dispatch_headers": {}, "consecutive_failures": 3, "is_blocked": true, "last_error": "boom", "updated_at": "x"},
            {"id": "r2", "model_alias": "gpt-5", "credential_id": "c2", "priority": 2, "compat": "openai", "real_model_id": "gpt-5"},
            {"id": "r3", "model_alias": "gone", "credential_id": "c1", "priority": 1}
        ]}));
        s.set("plans", json!([{"id": "pro", "name": "Pro", "description": "Teams", "is_default": false, "quota_def": {"requests": {"per_day": {"limit": 20000, "reset": "fixed_daily"}}}, "allowed_categories": null, "created_at": "x", "updated_at": "x"}]));
        s.set("cost_cap", json!({"cap_usd": 300, "period": "monthly", "enforcement_on": true, "spent_usd": 8.6, "used_percent": 2.8, "period_start": "x", "would_block_next": false}));
        s.set("settings", json!({"flags": [{"key": "cache_enabled", "value": true, "editable": true}, {"key": "x", "value": 1, "editable": false}], "sensitive": [{"key": "database_url", "configured": true, "preview": "postgres://…"}]}));
        s
    }

    fn built() -> Stack {
        let mut stack = Stack::new("local");
        build(&demo(), &mut stack);
        stack
    }

    #[test]
    fn a_key_is_never_exported_only_a_named_secret() {
        let stack = built();
        let cred = &stack.objects[&("credentials".to_string(), "openai.production".to_string())];
        assert_eq!(cred["raw_value"], json!("${secret.OPENAI_PRODUCTION_KEY}"));
        assert_eq!(cred["category"], json!("pro"));
        assert!(cred.get("id").is_none() && cred.get("masked_value").is_none());
        assert!(stack.key_vars.contains("OPENAI_PRODUCTION_KEY"));
        assert!(!stack
            .objects
            .contains_key(&("credentials".to_string(), "openai.revoked".to_string())));
        let all = serde_json::to_string(&stack.objects.values().collect::<Vec<_>>()).unwrap();
        assert!(
            !all.contains("***") && !all.contains("postgres://"),
            "{all}"
        );
    }

    #[test]
    fn a_local_address_becomes_an_environment_value_and_a_public_one_stays() {
        let stack = built();
        let ollama = &stack.objects[&("providers".to_string(), "ollama".to_string())];
        assert_eq!(ollama["base_url"], json!("${env.ollama_base_url}"));
        assert_eq!(stack.env["ollama_base_url"], "http://127.0.0.1:11434/v1");
        let openai = &stack.objects[&("providers".to_string(), "openai".to_string())];
        assert_eq!(openai["base_url"], json!("https://api.openai.com/v1"));
        assert!(openai.get("credential_count").is_none() && openai.get("metadata").is_none());
        assert!(!stack
            .objects
            .contains_key(&("providers".to_string(), "old".to_string())));
    }

    #[test]
    fn routes_live_in_their_model_by_credential_name_without_their_live_state() {
        let stack = built();
        let model = &stack.objects[&("models".to_string(), "gpt-5".to_string())];
        assert_eq!(
            model["routes"],
            json!([
                {"credential": "openai.production", "priority": 1, "real_model_id": "gpt-5"},
                {"credential": "openai.backup", "priority": 2, "real_model_id": "gpt-5"}
            ])
        );
        assert!(
            stack
                .notes
                .iter()
                .any(|n| n.contains("routes of model gone")),
            "{:?}",
            stack.notes
        );
    }

    #[test]
    fn plans_cost_cap_and_settings_keep_what_can_be_set_and_drop_counters() {
        let stack = built();
        let plan = &stack.objects[&("plans".to_string(), "pro".to_string())];
        assert_eq!(
            plan["quota_def"]["requests"]["per_day"]["limit"],
            json!(20000)
        );
        assert!(plan.get("created_at").is_none() && plan.get("allowed_categories").is_none());
        let gw = &stack.objects[&("gateway".to_string(), String::new())];
        assert_eq!(gw["cost_cap"], json!({"cap_usd": 300, "period": "monthly"}));
        assert_eq!(gw["settings"], json!({"cache_enabled": true}));
    }

    #[test]
    fn a_field_the_gateway_adds_later_is_reported_not_silently_dropped() {
        let stack = built();
        assert!(stack
            .unknown
            .contains(&("models".to_string(), "brand_new_field".to_string())));
        assert_eq!(stack.unknown.len(), 1, "{:?}", stack.unknown);
    }
}
