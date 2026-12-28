use std::collections::{BTreeMap, BTreeSet};

use serde_json::{json, Map, Value};

use super::gateway::{self, Snapshot, MODEL_FIELDS, PLAN_FIELDS, PROVIDER_FIELDS, TIER_FIELDS};
use super::project::{placeholders, substitute, Project, Secrets};
use super::Stack;

const ORDER: &[&str] = &[
    "tiers",
    "providers",
    "credentials",
    "models",
    "plans",
    "gateway",
];
const CREDENTIAL_FIELDS: &[&str] = &[
    "provider_slug",
    "label",
    "category",
    "raw_value",
    "secret_data",
];
const SECRET_FIELDS: &[&str] = &["raw_value", "secret_data"];
const ROUTE_FIELDS: &[&str] = &[
    "credential",
    "priority",
    "real_model_id",
    "compat",
    "base_url",
    "dispatch_headers",
];
const ROUTE_PATCHABLE: &[&str] = &["priority", "real_model_id", "compat", "base_url"];
const COST_CAP_FIELDS: &[&str] = &["cap_usd", "period"];

#[derive(Debug, Clone, PartialEq)]
pub struct FieldChange {
    pub field: String,
    pub from: Option<Value>,
    pub to: Value,
}

#[derive(Debug, Clone)]
pub enum Action {
    Create {
        kind: String,
        name: String,
        body: Value,
    },
    Update {
        kind: String,
        name: String,
        fields: Vec<FieldChange>,
        live: Value,
        desired: Value,
    },
    CreateRoute {
        model: String,
        credential: String,
        body: Value,
    },
    UpdateRoute {
        model: String,
        credential: String,
        route_id: String,
        fields: Vec<FieldChange>,
    },
    SetCostCap {
        fields: Vec<FieldChange>,
        body: Value,
    },
    SetSetting {
        key: String,
        from: Option<Value>,
        to: Value,
    },
}

#[derive(Debug, Default)]
pub struct Plan {
    pub actions: Vec<Action>,
    pub unchanged: usize,
    pub only_live: Vec<String>,
    pub key_vars_needed: BTreeSet<String>,
}

impl Plan {
    pub fn is_empty(&self) -> bool {
        self.actions.is_empty()
    }
}

pub fn same(a: &Value, b: &Value) -> bool {
    match (a, b) {
        (Value::Number(x), Value::Number(y)) => x.as_f64() == y.as_f64(),
        (Value::Array(x), Value::Array(y)) => {
            x.len() == y.len() && x.iter().zip(y).all(|(p, q)| same(p, q))
        }
        (Value::Object(x), Value::Object(y)) => {
            x.len() == y.len() && x.iter().all(|(k, v)| y.get(k).is_some_and(|w| same(v, w)))
        }
        _ => a == b,
    }
}

fn allowed_fields(kind: &str) -> Vec<&'static str> {
    match kind {
        "providers" => PROVIDER_FIELDS.to_vec(),
        "tiers" => TIER_FIELDS.to_vec(),
        "models" => {
            let mut f = MODEL_FIELDS.to_vec();
            f.push("routes");
            f
        }
        "plans" => PLAN_FIELDS.to_vec(),
        "credentials" => CREDENTIAL_FIELDS.to_vec(),
        "gateway" => vec!["cost_cap", "settings"],
        _ => Vec::new(),
    }
}

pub fn check_fields(project: &Project, live_settings: &BTreeSet<String>) -> Result<(), String> {
    let mut errors = Vec::new();
    for (key, body) in &project.objects {
        let (kind, _) = key;
        let file = project
            .sources
            .get(key)
            .map(|p| p.display().to_string())
            .unwrap_or_default();
        let Some(map) = body.as_object() else {
            errors.push(format!("{file}: expected `field: value` lines"));
            continue;
        };
        let allowed = allowed_fields(kind);
        for field in map.keys() {
            if !allowed.contains(&field.as_str()) {
                errors.push(format!(
                    "{file}: unknown field `{field}` (known: {})",
                    allowed.join(", ")
                ));
            }
        }
        if kind == "models" {
            for (i, route) in map
                .get("routes")
                .and_then(Value::as_array)
                .into_iter()
                .flatten()
                .enumerate()
            {
                let Some(r) = route.as_object() else {
                    errors.push(format!("{file}: route {} is not a map", i + 1));
                    continue;
                };
                if r.get("credential").and_then(Value::as_str).is_none() {
                    errors.push(format!(
                        "{file}: route {} needs `credential: <provider>.<label>`",
                        i + 1
                    ));
                }
                for field in r.keys() {
                    if !ROUTE_FIELDS.contains(&field.as_str()) {
                        errors.push(format!(
                            "{file}: route {}: unknown field `{field}` (known: {})",
                            i + 1,
                            ROUTE_FIELDS.join(", ")
                        ));
                    }
                }
            }
        }
        if kind == "gateway" {
            if let Some(cap) = map.get("cost_cap").and_then(Value::as_object) {
                for field in cap.keys() {
                    if !COST_CAP_FIELDS.contains(&field.as_str()) {
                        errors.push(format!(
                            "{file}: cost_cap: unknown field `{field}` (known: cap_usd, period)"
                        ));
                    }
                }
            }
            if let Some(settings) = map.get("settings").and_then(Value::as_object) {
                for key in settings.keys() {
                    if !live_settings.contains(key) {
                        errors.push(format!(
                            "{file}: the gateway has no editable setting `{key}`"
                        ));
                    }
                }
            }
        }
    }
    if errors.is_empty() {
        Ok(())
    } else {
        Err(format!(
            "The project has {} problem(s):\n  {}",
            errors.len(),
            errors.join("\n  ")
        ))
    }
}

pub fn resolve_env(project: &Project) -> Result<BTreeMap<(String, String), Value>, String> {
    let mut missing = BTreeSet::new();
    for body in project.objects.values() {
        let mut names = BTreeSet::new();
        placeholders(body, "env", &mut names);
        for n in names {
            if !project.env.contains_key(&n) {
                missing.insert(n);
            }
        }
    }
    if !missing.is_empty() {
        return Err(format!(
            "Missing environment values: {} (add them to env/<environment>.yaml)",
            missing.into_iter().collect::<Vec<_>>().join(", ")
        ));
    }
    let lookup = |n: &str| project.env.get(n).cloned();
    Ok(project
        .objects
        .iter()
        .map(|(k, v)| (k.clone(), substitute(v, "env", &lookup)))
        .collect())
}

pub fn credential_ids(snapshot: &Snapshot) -> BTreeMap<String, String> {
    let mut out = BTreeMap::new();
    for c in &snapshot.credentials {
        let get = |k: &str| c.get(k).and_then(Value::as_str).map(str::to_string);
        if let (Some(id), Some(p), Some(l)) = (get("id"), get("provider_slug"), get("label")) {
            out.insert(format!("{p}.{l}"), id);
        }
    }
    out
}

fn route_ids(snapshot: &Snapshot) -> BTreeMap<(String, String), String> {
    let names: BTreeMap<String, String> = credential_ids(snapshot)
        .into_iter()
        .map(|(n, id)| (id, n))
        .collect();
    let mut out = BTreeMap::new();
    for r in &snapshot.routes {
        let get = |k: &str| r.get(k).and_then(Value::as_str).map(str::to_string);
        if let (Some(id), Some(alias), Some(cred)) =
            (get("id"), get("model_alias"), get("credential_id"))
        {
            if let Some(name) = names.get(&cred) {
                out.insert((alias, name.clone()), id);
            }
        }
    }
    out
}

fn changes(desired: &Map<String, Value>, live: &Value, skip: &[&str]) -> Vec<FieldChange> {
    let mut out = Vec::new();
    for (field, to) in desired {
        if skip.contains(&field.as_str()) {
            continue;
        }
        let from = live.get(field).cloned();
        let equal = match &from {
            Some(f) => same(f, to),
            None => to.is_null(),
        };
        if !equal {
            out.push(FieldChange {
                field: field.clone(),
                from,
                to: to.clone(),
            });
        }
    }
    out
}

pub fn build(project: &Project, snapshot: &Snapshot) -> Result<Plan, String> {
    let desired = resolve_env(project)?;
    let mut live_stack = Stack::live();
    gateway::build(snapshot, &mut live_stack);
    let live = live_stack.objects;
    let routes = route_ids(snapshot);
    let mut plan = Plan::default();

    for kind in ORDER {
        for ((k, name), body) in desired.iter().filter(|((k, _), _)| k == kind) {
            let key = (k.clone(), name.clone());
            let Some(map) = body.as_object() else {
                continue;
            };
            if *kind == "gateway" {
                gateway_actions(map, live.get(&key), snapshot, &mut plan);
                continue;
            }
            match live.get(&key) {
                None => {
                    if *kind == "credentials" {
                        let mut names = BTreeSet::new();
                        placeholders(body, "secret", &mut names);
                        plan.key_vars_needed.extend(names);
                    }
                    let mut create = map.clone();
                    let routes_of_model = create.remove("routes");
                    plan.actions.push(Action::Create {
                        kind: k.clone(),
                        name: name.clone(),
                        body: Value::Object(create),
                    });
                    if let Some(Value::Array(rs)) = routes_of_model {
                        for r in rs {
                            route_create(name, &r, &mut plan);
                        }
                    }
                }
                Some(live_body) => {
                    let skip: &[&str] = if *kind == "credentials" {
                        SECRET_FIELDS
                    } else {
                        &["routes"]
                    };
                    let fields = changes(map, live_body, skip);
                    let mut changed = !fields.is_empty();
                    if !fields.is_empty() {
                        plan.actions.push(Action::Update {
                            kind: k.clone(),
                            name: name.clone(),
                            fields,
                            live: live_body.clone(),
                            desired: body.clone(),
                        });
                    }
                    if *kind == "models" {
                        changed |= route_actions(
                            name,
                            map.get("routes"),
                            live_body.get("routes"),
                            &routes,
                            &mut plan,
                        );
                    }
                    if !changed {
                        plan.unchanged += 1;
                    }
                }
            }
        }
    }
    for (kind, name) in live.keys() {
        if kind != "gateway" && !desired.contains_key(&(kind.clone(), name.clone())) {
            plan.only_live.push(format!("{kind}/{name}"));
        }
    }
    Ok(plan)
}

fn route_create(model: &str, route: &Value, plan: &mut Plan) {
    let credential = route
        .get("credential")
        .and_then(Value::as_str)
        .unwrap_or_default()
        .to_string();
    plan.actions.push(Action::CreateRoute {
        model: model.to_string(),
        credential,
        body: route.clone(),
    });
}

fn route_actions(
    model: &str,
    desired: Option<&Value>,
    live: Option<&Value>,
    ids: &BTreeMap<(String, String), String>,
    plan: &mut Plan,
) -> bool {
    let Some(desired) = desired.and_then(Value::as_array) else {
        return false;
    };
    let live_by_cred: BTreeMap<String, &Value> = live
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(|r| Some((r.get("credential")?.as_str()?.to_string(), r)))
        .collect();
    let mut changed = false;
    let mut seen = BTreeSet::new();
    for route in desired {
        let Some(cred) = route.get("credential").and_then(Value::as_str) else {
            continue;
        };
        seen.insert(cred.to_string());
        match (
            live_by_cred.get(cred),
            ids.get(&(model.to_string(), cred.to_string())),
        ) {
            (Some(live_route), Some(id)) => {
                let Some(map) = route.as_object() else {
                    continue;
                };
                let fields = changes(map, live_route, &["credential"]);
                if !fields.is_empty() {
                    changed = true;
                    plan.actions.push(Action::UpdateRoute {
                        model: model.to_string(),
                        credential: cred.to_string(),
                        route_id: id.clone(),
                        fields,
                    });
                }
            }
            _ => {
                changed = true;
                route_create(model, route, plan);
            }
        }
    }
    for cred in live_by_cred.keys() {
        if !seen.contains(cred) {
            plan.only_live
                .push(format!("models/{model} route via {cred}"));
        }
    }
    changed
}

fn gateway_actions(
    desired: &Map<String, Value>,
    live: Option<&Value>,
    snapshot: &Snapshot,
    plan: &mut Plan,
) {
    let mut changed = false;
    if let Some(cap) = desired.get("cost_cap").and_then(Value::as_object) {
        let live_cap = live
            .and_then(|l| l.get("cost_cap"))
            .cloned()
            .unwrap_or(Value::Null);
        let fields = changes(cap, &live_cap, &[]);
        if !fields.is_empty() {
            changed = true;
            let mut body = Map::new();
            for f in COST_CAP_FIELDS {
                if let Some(v) = cap.get(*f).or_else(|| snapshot.cost_cap.get(*f)) {
                    body.insert((*f).to_string(), v.clone());
                }
            }
            plan.actions.push(Action::SetCostCap {
                fields,
                body: Value::Object(body),
            });
        }
    }
    if let Some(settings) = desired.get("settings").and_then(Value::as_object) {
        let live_settings = live
            .and_then(|l| l.get("settings"))
            .cloned()
            .unwrap_or(Value::Null);
        for (key, to) in settings {
            let from = live_settings.get(key).cloned();
            if !from.as_ref().is_some_and(|f| same(f, to)) {
                changed = true;
                plan.actions.push(Action::SetSetting {
                    key: key.clone(),
                    from,
                    to: to.clone(),
                });
            }
        }
    }
    if !changed {
        plan.unchanged += 1;
    }
}

pub fn editable_settings(snapshot: &Snapshot) -> BTreeSet<String> {
    snapshot
        .settings
        .get("flags")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter(|f| f.get("editable").and_then(Value::as_bool) == Some(true))
        .filter_map(|f| f.get("key").and_then(Value::as_str).map(str::to_string))
        .collect()
}

fn short(v: &Value) -> String {
    let s = match v {
        Value::String(s) => s.clone(),
        other => other.to_string(),
    };
    if s.chars().count() > 60 {
        format!("{}…", s.chars().take(59).collect::<String>())
    } else {
        s
    }
}

fn leaf_changes(path: &str, from: Option<&Value>, to: &Value, out: &mut Vec<String>) {
    if let (Some(Value::Object(f)), Value::Object(t)) = (from, to) {
        let keys: BTreeSet<&String> = f.keys().chain(t.keys()).collect();
        for k in keys {
            let child = format!("{path}.{k}");
            match (f.get(k), t.get(k)) {
                (Some(a), Some(b)) if same(a, b) => {}
                (a, Some(b)) => leaf_changes(&child, a, b, out),
                (Some(a), None) => out.push(format!("{child}: {} → (unset)", short(a))),
                (None, None) => {}
            }
        }
        return;
    }
    match from {
        Some(f) => out.push(format!("{path}: {} → {}", short(f), short(to))),
        None => out.push(format!("{path}: (unset) → {}", short(to))),
    }
}

fn describe_fields(fields: &[FieldChange]) -> Vec<String> {
    let mut out = Vec::new();
    for f in fields {
        leaf_changes(&f.field, f.from.as_ref(), &f.to, &mut out);
    }
    out
}

pub fn render(plan: &Plan) -> String {
    let mut out = String::new();
    for action in &plan.actions {
        match action {
            Action::Create { kind, name, .. } => out.push_str(&format!("  + {kind}/{name}\n")),
            Action::Update {
                kind, name, fields, ..
            } => {
                out.push_str(&format!("  ~ {kind}/{name}\n"));
                for line in describe_fields(fields) {
                    out.push_str(&format!("      {line}\n"));
                }
            }
            Action::CreateRoute {
                model, credential, ..
            } => out.push_str(&format!("  + models/{model} route via {credential}\n")),
            Action::UpdateRoute {
                model,
                credential,
                fields,
                ..
            } => {
                out.push_str(&format!("  ~ models/{model} route via {credential}\n"));
                for line in describe_fields(fields) {
                    out.push_str(&format!("      {line}\n"));
                }
            }
            Action::SetCostCap { fields, .. } => {
                out.push_str("  ~ gateway cost_cap\n");
                for line in describe_fields(fields) {
                    out.push_str(&format!("      {line}\n"));
                }
            }
            Action::SetSetting { key, from, to } => out.push_str(&format!(
                "  ~ gateway setting {key}: {} → {}\n",
                from.as_ref().map(short).unwrap_or_else(|| "(unset)".into()),
                short(to)
            )),
        }
    }
    for item in &plan.only_live {
        out.push_str(&format!("  ! {item} is only in the gateway (kept)\n"));
    }
    out
}

pub struct Executor<'a> {
    pub http: &'a reqwest::Client,
    pub base: String,
    pub admin_key: &'a str,
}

impl Executor<'_> {
    async fn send(
        &self,
        method: reqwest::Method,
        path: &str,
        body: Option<&Value>,
    ) -> Result<Value, String> {
        let mut req = self
            .http
            .request(method.clone(), format!("{}{path}", self.base))
            .bearer_auth(self.admin_key);
        if let Some(b) = body {
            req = req.json(b);
        }
        let res = req
            .send()
            .await
            .map_err(|e| format!("{method} {path} failed: {e}"))?;
        let status = res.status();
        let text = res.text().await.unwrap_or_default();
        if !status.is_success() {
            let reason = serde_json::from_str::<Value>(&text)
                .ok()
                .and_then(|v| {
                    v.get("error")
                        .and_then(|e| e.get("message").or(Some(e)))
                        .or_else(|| v.get("message"))
                        .map(short)
                })
                .unwrap_or_else(|| text.chars().take(200).collect());
            return Err(format!("{method} {path}: {status}: {reason}"));
        }
        Ok(serde_json::from_str(&text).unwrap_or(Value::Null))
    }

    pub async fn credential_ids(&self) -> Result<BTreeMap<String, String>, String> {
        let body = self
            .send(reqwest::Method::GET, "/admin/credentials", None)
            .await?;
        let mut snap = Snapshot::default();
        snap.set("credentials", body);
        Ok(credential_ids(&snap))
    }
}

fn path_part(s: &str) -> String {
    let mut out = String::new();
    for b in s.bytes() {
        if b.is_ascii_alphanumeric() || b"-._~".contains(&b) {
            out.push(b as char);
        } else {
            out.push_str(&format!("%{b:02X}"));
        }
    }
    out
}

fn patch_of(fields: &[FieldChange], allowed: Option<&[&str]>) -> Value {
    let mut body = Map::new();
    for f in fields {
        if allowed.is_none_or(|a| a.contains(&f.field.as_str())) {
            body.insert(f.field.clone(), f.to.clone());
        }
    }
    Value::Object(body)
}

fn merged(live: &Value, desired: &Value, writable: &[&str]) -> Value {
    let mut body = Map::new();
    for source in [live, desired] {
        for f in writable {
            if let Some(v) = source.get(*f) {
                body.insert((*f).to_string(), v.clone());
            }
        }
    }
    Value::Object(body)
}

pub async fn apply(
    plan: &Plan,
    exec: &Executor<'_>,
    secrets: &Secrets,
    mut done: impl FnMut(&str),
) -> Result<usize, String> {
    let missing: Vec<&String> = plan
        .key_vars_needed
        .iter()
        .filter(|s| secrets.get(s).is_none())
        .collect();
    if !missing.is_empty() {
        return Err(format!(
            "Missing secrets for the new keys: {} (set them in the environment, .env.local or .env.<environment>)",
            missing.into_iter().cloned().collect::<Vec<_>>().join(", ")
        ));
    }
    let lookup = |n: &str| secrets.get(n);
    let mut cred_ids: Option<BTreeMap<String, String>> = None;
    let mut applied = 0;
    use reqwest::Method;
    for action in &plan.actions {
        let label = match action {
            Action::Create { kind, name, body } => {
                match kind.as_str() {
                    "tiers" => {
                        exec.send(Method::POST, "/admin/credential-categories", Some(body))
                            .await?
                    }
                    "providers" => {
                        exec.send(Method::POST, "/admin/providers", Some(body))
                            .await?
                    }
                    "models" => exec.send(Method::POST, "/admin/models", Some(body)).await?,
                    "plans" => {
                        exec.send(Method::POST, "/admin/quota/plans", Some(body))
                            .await?
                    }
                    "credentials" => {
                        let resolved = substitute(body, "secret", &lookup);
                        exec.send(Method::POST, "/admin/credentials", Some(&resolved))
                            .await?
                    }
                    _ => Value::Null,
                };
                if kind == "credentials" {
                    cred_ids = None;
                }
                format!("+ {kind}/{name}")
            }
            Action::Update {
                kind,
                name,
                fields,
                live,
                desired,
            } => {
                match kind.as_str() {
                    "tiers" => {
                        exec.send(
                            Method::PATCH,
                            &format!("/admin/credential-categories/{}", path_part(name)),
                            Some(&patch_of(fields, None)),
                        )
                        .await?
                    }
                    "providers" => {
                        exec.send(
                            Method::POST,
                            "/admin/providers",
                            Some(&merged(live, desired, PROVIDER_FIELDS)),
                        )
                        .await?
                    }
                    "models" => {
                        exec.send(
                            Method::POST,
                            "/admin/models",
                            Some(&merged(live, desired, MODEL_FIELDS)),
                        )
                        .await?
                    }
                    "plans" => {
                        exec.send(
                            Method::PUT,
                            &format!("/admin/quota/plans/{}", path_part(name)),
                            Some(&patch_of(fields, None)),
                        )
                        .await?
                    }
                    "credentials" => {
                        if cred_ids.is_none() {
                            cred_ids = Some(exec.credential_ids().await?);
                        }
                        let id = cred_ids
                            .as_ref()
                            .and_then(|m| m.get(name))
                            .ok_or_else(|| format!("credential {name} not found"))?;
                        exec.send(
                            Method::PATCH,
                            &format!("/admin/credentials/{}", path_part(id)),
                            Some(&patch_of(fields, Some(&["category"]))),
                        )
                        .await?
                    }
                    _ => Value::Null,
                };
                format!("~ {kind}/{name}")
            }
            Action::CreateRoute {
                model,
                credential,
                body,
            } => {
                if cred_ids.is_none() {
                    cred_ids = Some(exec.credential_ids().await?);
                }
                let id = cred_ids
                    .as_ref()
                    .and_then(|m| m.get(credential))
                    .ok_or_else(|| format!("route of {model}: no key named {credential} in the gateway or the project"))?;
                let mut create = Map::new();
                create.insert("model_alias".into(), json!(model));
                create.insert("credential_id".into(), json!(id));
                if let Some(map) = body.as_object() {
                    for (k, v) in map {
                        if k != "credential" {
                            create.insert(k.clone(), v.clone());
                        }
                    }
                }
                exec.send(Method::POST, "/admin/routes", Some(&Value::Object(create)))
                    .await?;
                format!("+ models/{model} route via {credential}")
            }
            Action::UpdateRoute {
                model,
                credential,
                route_id,
                fields,
            } => {
                exec.send(
                    Method::PATCH,
                    &format!("/admin/routes/{}", path_part(route_id)),
                    Some(&patch_of(fields, Some(ROUTE_PATCHABLE))),
                )
                .await?;
                format!("~ models/{model} route via {credential}")
            }
            Action::SetCostCap { body, .. } => {
                exec.send(Method::PUT, "/admin/cost-cap", Some(body))
                    .await?;
                "~ gateway cost_cap".to_string()
            }
            Action::SetSetting { key, to, .. } => {
                exec.send(
                    Method::PUT,
                    "/admin/settings/runtime",
                    Some(&json!({"key": key, "value": to})),
                )
                .await?;
                format!("~ gateway setting {key}")
            }
        };
        applied += 1;
        done(&label);
    }
    Ok(applied)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::path::PathBuf;

    fn snapshot() -> Snapshot {
        let mut s = Snapshot::default();
        s.set("providers", json!({"rows": [{"slug": "openai", "name": "OpenAI", "base_url": "http://127.0.0.1:8151/openai/v1", "compat": "openai", "auth_type": "api_key", "archived_at": null}]}));
        s.set("credentials", json!({"rows": [{"id": "c1", "provider_slug": "openai", "label": "production", "category": "pro", "status": "active", "masked_fields": {"value": "***"}}]}));
        s.set(
            "tiers",
            json!({"rows": [{"slug": "pro", "name": "Pro tier", "max_attempts": 3}]}),
        );
        s.set("models", json!({"rows": [{"alias": "gpt-5", "provider_slug": "openai", "real_model_id": "gpt-5", "kind": "chat", "cost_per_1k_input_tokens": 0.00125, "archived_at": null}]}));
        s.set("routes", json!({"rows": [{"id": "r1", "model_alias": "gpt-5", "credential_id": "c1", "priority": 1, "real_model_id": "gpt-5"}]}));
        s.set("plans", json!([{"id": "pro", "name": "Pro", "is_default": false, "quota_def": {"requests": {"per_day": {"limit": 20000}}}}, {"id": "legacy", "name": "Legacy"}]));
        s.set(
            "cost_cap",
            json!({"cap_usd": 300.0, "period": "monthly", "spent_usd": 3}),
        );
        s.set(
            "settings",
            json!({"flags": [{"key": "cache_enabled", "value": true, "editable": true}]}),
        );
        s
    }

    fn project_from(stack: &Stack, env: &[(&str, &str)]) -> Project {
        let mut p = Project::default();
        for (k, v) in &stack.objects {
            p.objects.insert(k.clone(), v.clone());
            p.sources.insert(
                k.clone(),
                PathBuf::from(format!("stack/{}/{}.yaml", k.0, k.1)),
            );
        }
        p.env = env
            .iter()
            .map(|(a, b)| (a.to_string(), b.to_string()))
            .collect();
        p
    }

    fn exported() -> Stack {
        let mut stack = Stack::new("local");
        gateway::build(&snapshot(), &mut stack);
        stack
    }

    #[test]
    fn an_export_applied_to_the_same_gateway_changes_nothing() {
        let stack = exported();
        let project = project_from(
            &stack,
            &[("openai_base_url", "http://127.0.0.1:8151/openai/v1")],
        );
        let plan = build(&project, &snapshot()).unwrap();
        assert!(plan.is_empty(), "{}", render(&plan));
        assert_eq!(plan.unchanged, 7);
    }

    #[test]
    fn an_export_applied_to_an_empty_gateway_creates_everything_in_order() {
        let stack = exported();
        let project = project_from(&stack, &[("openai_base_url", "https://api.openai.com/v1")]);
        let plan = build(&project, &Snapshot::default()).unwrap();
        let text = render(&plan);
        let order: Vec<&str> = text.lines().map(str::trim).collect();
        assert_eq!(
            order,
            vec![
                "+ tiers/pro",
                "+ providers/openai",
                "+ credentials/openai.production",
                "+ models/gpt-5",
                "+ models/gpt-5 route via openai.production",
                "+ plans/legacy",
                "+ plans/pro",
                "~ gateway cost_cap",
                "cap_usd: (unset) → 300.0",
                "period: (unset) → monthly",
                "~ gateway setting cache_enabled: (unset) → true",
            ]
        );
        assert_eq!(
            plan.key_vars_needed,
            BTreeSet::from(["OPENAI_PRODUCTION_KEY".to_string()])
        );
        let Action::Create { body, .. } = &plan.actions[1] else {
            panic!()
        };
        assert_eq!(body["base_url"], json!("https://api.openai.com/v1"));
    }

    #[test]
    fn a_change_in_git_shows_field_by_field_and_what_only_the_gateway_has_is_kept() {
        let stack = exported();
        let mut project = project_from(
            &stack,
            &[("openai_base_url", "http://127.0.0.1:8151/openai/v1")],
        );
        project
            .objects
            .remove(&("plans".to_string(), "legacy".to_string()));
        let pro = project
            .objects
            .get_mut(&("plans".to_string(), "pro".to_string()))
            .unwrap();
        pro["quota_def"]["requests"]["per_day"]["limit"] = json!(25000);
        let model = project
            .objects
            .get_mut(&("models".to_string(), "gpt-5".to_string()))
            .unwrap();
        model["routes"][0]["priority"] = json!(3);
        let plan = build(&project, &snapshot()).unwrap();
        let text = render(&plan);
        assert!(
            text.contains("~ plans/pro\n      quota_def.requests.per_day.limit: 20000 → 25000\n"),
            "{text}"
        );
        assert!(
            text.contains("~ models/gpt-5 route via openai.production\n      priority: 1 → 3"),
            "{text}"
        );
        assert!(
            text.contains("! plans/legacy is only in the gateway (kept)"),
            "{text}"
        );
        let Action::UpdateRoute { route_id, .. } = plan
            .actions
            .iter()
            .find(|a| matches!(a, Action::UpdateRoute { .. }))
            .unwrap()
        else {
            panic!()
        };
        assert_eq!(route_id, "r1");
    }

    #[test]
    fn a_missing_environment_value_or_an_unknown_field_stops_before_anything() {
        let stack = exported();
        let project = project_from(&stack, &[]);
        assert!(build(&project, &snapshot())
            .unwrap_err()
            .contains("Missing environment values: openai_base_url"));
        let mut project = project_from(&stack, &[("openai_base_url", "x")]);
        project
            .objects
            .get_mut(&("plans".to_string(), "pro".to_string()))
            .unwrap()["nmae"] = json!("typo");
        project
            .objects
            .get_mut(&("gateway".to_string(), String::new()))
            .unwrap()["settings"]["no_such"] = json!(1);
        let err = check_fields(&project, &editable_settings(&snapshot())).unwrap_err();
        assert!(
            err.contains("stack/plans/pro.yaml: unknown field `nmae`"),
            "{err}"
        );
        assert!(err.contains("no editable setting `no_such`"), "{err}");
    }

    #[test]
    fn numbers_compare_by_value() {
        assert!(same(&json!(300), &json!(300.0)));
        assert!(same(&json!({"a": [1, 2.5]}), &json!({"a": [1.0, 2.5]})));
        assert!(!same(&json!(1), &json!("1")));
    }
}
