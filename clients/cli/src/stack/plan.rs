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
    "live_pool",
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
const ROUTE_PATCHABLE: &[&str] = &[
    "priority",
    "real_model_id",
    "compat",
    "base_url",
    "dispatch_headers",
];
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
    pub kept: Vec<String>,
    pub conflicts: Vec<(String, Vec<Action>)>,
    pub record: Vec<String>,
    pub forget: Vec<String>,
    pub trace: TraceState,
    pub previous: Trace,
}

#[derive(Debug, Default, Clone, PartialEq)]
pub enum TraceState {
    #[default]
    Unsupported,
    FirstSync,
    Used,
}

pub type Trace = BTreeMap<String, (String, String)>;

fn canonical(v: &Value) -> Value {
    match v {
        Value::Number(n) => match n.as_f64() {
            Some(f) if n.is_f64() && f.fract() == 0.0 && f.abs() < 9.0e15 => json!(f as i64),
            _ => v.clone(),
        },
        Value::Array(items) => Value::Array(items.iter().map(canonical).collect()),
        Value::Object(map) => {
            Value::Object(map.iter().map(|(k, x)| (k.clone(), canonical(x))).collect())
        }
        other => other.clone(),
    }
}

fn header_names(route: &Value) -> Value {
    let mut route = route.clone();
    if let Some(headers) = route.get_mut("dispatch_headers") {
        if let Some(map) = headers.as_object() {
            *headers = Value::Object(map.keys().map(|k| (k.clone(), json!("set"))).collect());
        }
    }
    route
}

pub fn fingerprint(v: &Value) -> String {
    let text = serde_json::to_string(&canonical(v)).unwrap_or_default();
    crate::crypto::sha256_hex(text.as_bytes())[..32].to_string()
}

pub fn parts(objects: &BTreeMap<(String, String), Value>) -> BTreeMap<String, Value> {
    let mut out = BTreeMap::new();
    for ((kind, name), body) in objects {
        if kind == "gateway" {
            if let Some(cap) = body.get("cost_cap").filter(|c| !c.is_null()) {
                out.insert("gateway/cost_cap".to_string(), cap.clone());
            }
            for (k, v) in body
                .get("settings")
                .and_then(Value::as_object)
                .into_iter()
                .flatten()
            {
                out.insert(format!("gateway/setting/{k}"), v.clone());
            }
            continue;
        }
        let mut part = body.clone();
        if kind == "models" {
            if let Some(Value::Array(routes)) = part.get_mut("routes") {
                for r in routes.iter_mut() {
                    *r = header_names(r);
                }
            }
        }
        if kind == "credentials" {
            if let Some(map) = part.as_object_mut() {
                for f in SECRET_FIELDS {
                    map.remove(*f);
                }
            }
        }
        out.insert(format!("{kind}/{name}"), part);
    }
    out
}

enum Decision {
    Apply,
    KeepLive,
    Conflict,
}

fn decide(
    trace: Option<&Trace>,
    id: &str,
    source: Option<&Value>,
    live: Option<&Value>,
) -> Decision {
    let Some((src_fp, live_fp)) = trace.and_then(|t| t.get(id)) else {
        return Decision::Apply;
    };
    let git_changed = source.map(fingerprint).as_deref() != Some(src_fp.as_str());
    let gateway_changed = live.map(fingerprint).as_deref() != Some(live_fp.as_str());
    match (git_changed, gateway_changed) {
        (_, false) => Decision::Apply,
        (false, true) => Decision::KeepLive,
        (true, true) => Decision::Conflict,
    }
}

struct Ctx<'a> {
    trace: Option<&'a Trace>,
    force: bool,
    source: BTreeMap<String, Value>,
    live: BTreeMap<String, Value>,
}

fn merge(plan: &mut Plan, sub: Plan, id: String, ctx: &Ctx) {
    plan.only_live.extend(sub.only_live);
    if sub.actions.is_empty() {
        plan.unchanged += 1;
        let source = ctx.source.get(&id).map(fingerprint);
        let live = ctx.live.get(&id).map(fingerprint);
        let changed_since = ctx
            .trace
            .and_then(|t| t.get(&id))
            .is_some_and(|(_, recorded)| live.as_deref() != Some(recorded.as_str()));
        if changed_since && source != live && !ctx.force {
            plan.kept.push(id);
        } else {
            plan.record.push(id);
        }
        return;
    }
    let decision = if ctx.force {
        Decision::Apply
    } else {
        decide(ctx.trace, &id, ctx.source.get(&id), ctx.live.get(&id))
    };
    match decision {
        Decision::Apply => {
            plan.actions.extend(sub.actions);
            plan.key_vars_needed.extend(sub.key_vars_needed);
            plan.record.push(id);
        }
        Decision::KeepLive => plan.kept.push(id),
        Decision::Conflict => plan.conflicts.push((id, sub.actions)),
    }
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

#[cfg(test)]
pub fn build(project: &Project, snapshot: &Snapshot) -> Result<Plan, String> {
    build_with(project, snapshot, None, false)
}

pub fn build_with(
    project: &Project,
    snapshot: &Snapshot,
    trace: Option<&Trace>,
    force: bool,
) -> Result<Plan, String> {
    let desired = resolve_env(project)?;
    let mut live_stack = Stack::live();
    gateway::build(snapshot, &mut live_stack);
    let live = live_stack.objects;
    let routes = route_ids(snapshot);
    let known_keys: BTreeSet<String> = desired
        .keys()
        .chain(live.keys())
        .filter(|(k, _)| k == "credentials")
        .map(|(_, n)| n.clone())
        .collect();
    let mut unknown_keys = Vec::new();
    for ((k, model), body) in &desired {
        if k != "models" {
            continue;
        }
        for r in body
            .get("routes")
            .and_then(Value::as_array)
            .into_iter()
            .flatten()
        {
            let cred = r
                .get("credential")
                .and_then(Value::as_str)
                .unwrap_or_default();
            if !known_keys.contains(cred) {
                unknown_keys.push(format!("models/{model} route via {cred}"));
            }
        }
    }
    if !unknown_keys.is_empty() {
        return Err(format!(
            "No active key with that name in the project or the gateway, for: {}. Add the key under stack/credentials/, or remove the route.",
            unknown_keys.join(", ")
        ));
    }
    let ctx = Ctx {
        trace,
        force,
        source: parts(&desired),
        live: parts(&live),
    };
    let mut plan = Plan {
        previous: trace.cloned().unwrap_or_default(),
        trace: match trace {
            None => TraceState::Unsupported,
            Some(t) if t.is_empty() => TraceState::FirstSync,
            Some(_) => TraceState::Used,
        },
        ..Plan::default()
    };

    for kind in ORDER {
        for ((k, name), body) in desired.iter().filter(|((k, _), _)| k == kind) {
            let key = (k.clone(), name.clone());
            let Some(map) = body.as_object() else {
                continue;
            };
            if *kind == "gateway" {
                if let Some(cap) = map.get("cost_cap") {
                    let mut sub = Plan::default();
                    let mut only = Map::new();
                    only.insert("cost_cap".into(), cap.clone());
                    gateway_actions(&only, live.get(&key), snapshot, &mut sub);
                    merge(&mut plan, sub, "gateway/cost_cap".to_string(), &ctx);
                }
                for (setting, value) in map
                    .get("settings")
                    .and_then(Value::as_object)
                    .into_iter()
                    .flatten()
                {
                    let mut sub = Plan::default();
                    let mut only = Map::new();
                    only.insert("settings".into(), json!({ setting.clone(): value.clone() }));
                    gateway_actions(&only, live.get(&key), snapshot, &mut sub);
                    merge(&mut plan, sub, format!("gateway/setting/{setting}"), &ctx);
                }
                continue;
            }
            let mut sub = Plan::default();
            match live.get(&key) {
                None => {
                    if *kind == "credentials" {
                        let mut names = BTreeSet::new();
                        placeholders(body, "secret", &mut names);
                        sub.key_vars_needed.extend(names);
                    }
                    let mut create = map.clone();
                    let routes_of_model = create.remove("routes");
                    sub.actions.push(Action::Create {
                        kind: k.clone(),
                        name: name.clone(),
                        body: Value::Object(create),
                    });
                    if let Some(Value::Array(rs)) = routes_of_model {
                        for r in rs {
                            route_create(name, &r, &mut sub);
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
                    if !fields.is_empty() {
                        sub.actions.push(Action::Update {
                            kind: k.clone(),
                            name: name.clone(),
                            fields,
                            live: live_body.clone(),
                            desired: body.clone(),
                        });
                    }
                    if *kind == "models" {
                        route_actions(
                            name,
                            map.get("routes"),
                            live_body.get("routes"),
                            &routes,
                            &mut sub,
                        );
                    }
                }
            }
            merge(&mut plan, sub, format!("{k}/{name}"), &ctx);
        }
    }
    for (kind, name) in live.keys() {
        if kind != "gateway" && !desired.contains_key(&(kind.clone(), name.clone())) {
            plan.only_live.push(format!("{kind}/{name}"));
        }
    }
    if let Some(t) = trace {
        plan.forget = t
            .keys()
            .filter(|id| !ctx.source.contains_key(*id))
            .cloned()
            .collect();
    }
    Ok(plan)
}

fn route_create(model: &str, route: &Value, plan: &mut Plan) {
    let credential = route
        .get("credential")
        .and_then(Value::as_str)
        .unwrap_or_default()
        .to_string();
    let mut names = BTreeSet::new();
    placeholders(route, "secret", &mut names);
    plan.key_vars_needed.extend(names);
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
                let compared = header_names(route);
                let Some(compared) = compared.as_object() else {
                    continue;
                };
                let mut fields = changes(compared, &header_names(live_route), &["credential"]);
                for f in fields.iter_mut() {
                    if f.field == "dispatch_headers" {
                        f.to = map.get("dispatch_headers").cloned().unwrap_or(Value::Null);
                    }
                }
                if !fields.is_empty() {
                    changed = true;
                    let mut names = BTreeSet::new();
                    for f in &fields {
                        placeholders(&f.to, "secret", &mut names);
                    }
                    plan.key_vars_needed.extend(names);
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
    render_actions(&plan.actions, "  ", &mut out);
    for (id, actions) in &plan.conflicts {
        out.push_str(&format!("  x {id} changed both in git and in the gateway since the last apply (gateway → git):\n"));
        render_actions(actions, "      ", &mut out);
    }
    for id in &plan.kept {
        out.push_str(&format!(
            "  = {id} changed in the gateway since the last apply (kept; `tide export` brings it into git, --force applies the files' values)\n"
        ));
    }
    for item in &plan.only_live {
        out.push_str(&format!("  ! {item} is only in the gateway (kept)\n"));
    }
    out
}

fn render_actions(actions: &[Action], pad: &str, out: &mut String) {
    let detail = format!("{pad}    ");
    let mut lines = |head: String, fields: &[FieldChange]| {
        out.push_str(&format!("{pad}{head}\n"));
        for line in describe_fields(fields) {
            out.push_str(&format!("{detail}{line}\n"));
        }
    };
    for action in actions {
        match action {
            Action::Create { kind, name, .. } => lines(format!("+ {kind}/{name}"), &[]),
            Action::Update {
                kind, name, fields, ..
            } => lines(format!("~ {kind}/{name}"), fields),
            Action::CreateRoute {
                model, credential, ..
            } => lines(format!("+ models/{model} route via {credential}"), &[]),
            Action::UpdateRoute {
                model,
                credential,
                fields,
                ..
            } => lines(format!("~ models/{model} route via {credential}"), fields),
            Action::SetCostCap { fields, .. } => lines("~ gateway cost_cap".to_string(), fields),
            Action::SetSetting { key, from, to } => lines(
                format!(
                    "~ gateway setting {key}: {} → {}",
                    from.as_ref().map(short).unwrap_or_else(|| "(unset)".into()),
                    short(to)
                ),
                &[],
            ),
        }
    }
}

pub struct Executor<'a> {
    pub http: &'a reqwest::Client,
    pub base: String,
    pub admin_key: &'a str,
}

impl Executor<'_> {
    pub async fn send(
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

pub async fn fetch_trace(
    http: &reqwest::Client,
    gateway_url: &str,
    admin_key: &str,
) -> Result<Option<Trace>, String> {
    let base = gateway_url.trim_end_matches('/');
    let res = http
        .get(format!("{base}/admin/stack/applied"))
        .bearer_auth(admin_key)
        .send()
        .await
        .map_err(|e| format!("GET /admin/stack/applied failed: {e}"))?;
    if res.status() == reqwest::StatusCode::NOT_FOUND
        || res.status() == reqwest::StatusCode::METHOD_NOT_ALLOWED
    {
        return Ok(None);
    }
    if !res.status().is_success() {
        return Err(format!("GET /admin/stack/applied: {}", res.status()));
    }
    let body: Value = res
        .json()
        .await
        .map_err(|e| format!("GET /admin/stack/applied: {e}"))?;
    let mut trace = Trace::new();
    for (id, entry) in body
        .get("objects")
        .and_then(Value::as_object)
        .into_iter()
        .flatten()
    {
        let get = |k: &str| entry.get(k).and_then(Value::as_str).map(str::to_string);
        if let (Some(source), Some(live)) = (get("source"), get("live")) {
            trace.insert(id.clone(), (source, live));
        }
    }
    Ok(Some(trace))
}

pub fn git_revision(dir: &std::path::Path) -> String {
    let run = |args: &[&str]| {
        std::process::Command::new("git")
            .arg("-C")
            .arg(dir)
            .args(args)
            .output()
            .ok()
            .filter(|o| o.status.success())
            .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
    };
    let Some(head) = run(&["rev-parse", "--short=12", "HEAD"]).filter(|h| !h.is_empty()) else {
        return String::new();
    };
    let dirty = run(&["status", "--porcelain", "--", "stack", "env", "tide.yaml"])
        .is_some_and(|o| !o.is_empty());
    if dirty {
        format!("{head}+changes")
    } else {
        head
    }
}

fn action_id(action: &Action) -> String {
    match action {
        Action::Create { kind, name, .. } | Action::Update { kind, name, .. } => {
            format!("{kind}/{name}")
        }
        Action::CreateRoute { model, .. } | Action::UpdateRoute { model, .. } => {
            format!("models/{model}")
        }
        Action::SetCostCap { .. } => "gateway/cost_cap".to_string(),
        Action::SetSetting { key, .. } => format!("gateway/setting/{key}"),
    }
}

fn trace_entries(
    plan: &Plan,
    source_parts: &BTreeMap<String, Value>,
    live_parts: &BTreeMap<String, Value>,
    done: usize,
) -> Map<String, Value> {
    let done = done.min(plan.actions.len());
    let pending: BTreeSet<String> = plan.actions[done..].iter().map(action_id).collect();
    let touched: BTreeSet<String> = plan.actions[..done].iter().map(action_id).collect();
    let mut objects = Map::new();
    for id in touched.intersection(&pending) {
        if let (Some((source, _)), Some(now)) = (plan.previous.get(id), live_parts.get(id)) {
            objects.insert(
                id.clone(),
                json!({"source": source, "live": fingerprint(now)}),
            );
        }
    }
    for id in plan.record.iter().filter(|id| !pending.contains(*id)) {
        if let (Some(source), Some(now)) = (source_parts.get(id), live_parts.get(id)) {
            objects.insert(
                id.clone(),
                json!({"source": fingerprint(source), "live": fingerprint(now)}),
            );
        }
    }
    objects
}

pub async fn record_trace(
    project: &Project,
    plan: &Plan,
    exec: &Executor<'_>,
    revision: &str,
    done: usize,
) -> Result<usize, String> {
    let snapshot = super::fetch_gateway(exec.http, &exec.base, exec.admin_key).await?;
    let mut live = Stack::live();
    gateway::build(&snapshot, &mut live);
    let live_parts = parts(&live.objects);
    let source_parts = parts(&resolve_env(project)?);
    let objects = trace_entries(plan, &source_parts, &live_parts, done);
    let count = objects.len();
    let body = json!({"revision": revision, "objects": objects, "forget": plan.forget});
    exec.send(reqwest::Method::PUT, "/admin/stack/applied", Some(&body))
        .await?;
    Ok(count)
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
            "Missing secrets for the new keys: {} (set them in the environment or in .env.<environment>; for the local environment, in .env.local or .env)",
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
                        let mut resolved = substitute(body, "secret", &lookup);
                        let pool = resolved.as_object_mut().and_then(|m| m.remove("live_pool"));
                        exec.send(Method::POST, "/admin/credentials", Some(&resolved))
                            .await?;
                        if pool == Some(json!(false)) {
                            let ids = exec.credential_ids().await?;
                            let id = ids.get(name).ok_or_else(|| {
                                format!("credential {name} not found after creating it")
                            })?;
                            exec.send(
                                Method::PATCH,
                                &format!("/admin/credentials/{}", path_part(id)),
                                Some(&json!({"live_pool": false})),
                            )
                            .await?;
                        }
                        Value::Null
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
                            Some(&patch_of(fields, Some(&["category", "live_pool"]))),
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
                let body = &substitute(body, "secret", &lookup);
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
                    Some(&substitute(
                        &patch_of(fields, Some(ROUTE_PATCHABLE)),
                        "secret",
                        &lookup,
                    )),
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
        assert_eq!(plan.unchanged, 8);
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

    fn trace_of(project: &Project, snap: &Snapshot) -> Trace {
        let desired = resolve_env(project).unwrap();
        let mut live = Stack::live();
        gateway::build(snap, &mut live);
        let live_parts = parts(&live.objects);
        parts(&desired)
            .into_iter()
            .map(|(id, v)| {
                let l = fingerprint(live_parts.get(&id).unwrap());
                (id, (fingerprint(&v), l))
            })
            .collect()
    }

    fn deployed() -> (Project, Trace) {
        let project = project_from(
            &exported(),
            &[("openai_base_url", "http://127.0.0.1:8151/openai/v1")],
        );
        let trace = trace_of(&project, &snapshot());
        (project, trace)
    }

    fn renamed_in_gateway(name: &str) -> Snapshot {
        let mut snap = snapshot();
        snap.plans[0]["name"] = json!(name);
        snap
    }

    #[test]
    fn a_change_made_only_in_the_gateway_is_kept() {
        let (project, trace) = deployed();
        let plan = build_with(
            &project,
            &renamed_in_gateway("Pro (sales)"),
            Some(&trace),
            false,
        )
        .unwrap();
        assert!(plan.actions.is_empty(), "{}", render(&plan));
        assert_eq!(plan.kept, vec!["plans/pro".to_string()]);
        assert!(!plan.record.contains(&"plans/pro".to_string()));
        assert!(
            render(&plan).contains("= plans/pro changed in the gateway since the last apply (kept")
        );
    }

    #[test]
    fn a_change_made_only_in_git_is_applied() {
        let (mut project, trace) = deployed();
        project
            .objects
            .get_mut(&("plans".to_string(), "pro".to_string()))
            .unwrap()["name"] = json!("Pro 2");
        let plan = build_with(&project, &snapshot(), Some(&trace), false).unwrap();
        assert_eq!(render(&plan).lines().next(), Some("  ~ plans/pro"));
        assert!(plan.kept.is_empty() && plan.conflicts.is_empty());
        assert_eq!(plan.trace, TraceState::Used);
    }

    #[test]
    fn a_change_made_on_both_sides_is_a_conflict_unless_forced() {
        let (mut project, trace) = deployed();
        project
            .objects
            .get_mut(&("plans".to_string(), "pro".to_string()))
            .unwrap()["name"] = json!("Pro 2");
        let snap = renamed_in_gateway("Pro (sales)");
        let plan = build_with(&project, &snap, Some(&trace), false).unwrap();
        assert!(plan.actions.is_empty());
        assert_eq!(plan.conflicts.len(), 1);
        let text = render(&plan);
        assert!(
            text.contains("x plans/pro changed both in git and in the gateway"),
            "{text}"
        );
        assert!(text.contains("name: Pro (sales) → Pro 2"), "{text}");
        let forced = build_with(&project, &snap, Some(&trace), true).unwrap();
        assert_eq!(forced.actions.len(), 1);
        assert!(forced.conflicts.is_empty());
    }

    #[test]
    fn without_a_trace_git_wins_and_the_first_sync_is_said() {
        let (project, _) = deployed();
        let plan = build_with(
            &project,
            &renamed_in_gateway("Pro (sales)"),
            Some(&Trace::new()),
            false,
        )
        .unwrap();
        assert_eq!(plan.trace, TraceState::FirstSync);
        assert_eq!(plan.actions.len(), 1);
    }

    #[test]
    fn a_trace_entry_whose_file_is_gone_is_forgotten() {
        let (mut project, mut trace) = deployed();
        project
            .objects
            .remove(&("plans".to_string(), "legacy".to_string()));
        trace.insert("plans/gone".into(), ("aaaaaaaa".into(), "bbbbbbbb".into()));
        let plan = build_with(&project, &snapshot(), Some(&trace), false).unwrap();
        assert_eq!(
            plan.forget,
            vec!["plans/gone".to_string(), "plans/legacy".to_string()]
        );
    }

    #[test]
    fn fingerprints_ignore_how_a_number_is_written_and_never_hold_a_key() {
        assert_eq!(
            fingerprint(&json!({"cap_usd": 300})),
            fingerprint(&json!({"cap_usd": 300.0}))
        );
        assert_ne!(
            fingerprint(&json!({"cap_usd": 300})),
            fingerprint(&json!({"cap_usd": 301}))
        );
        assert_eq!(fingerprint(&json!({})).len(), 32);
        let mut objects = BTreeMap::new();
        objects.insert(
            ("credentials".to_string(), "openai.production".to_string()),
            json!({"provider_slug": "openai", "label": "production", "raw_value": "sk-live"}),
        );
        assert_eq!(
            parts(&objects)["credentials/openai.production"],
            json!({"provider_slug": "openai", "label": "production"})
        );
    }

    #[test]
    fn numbers_compare_by_value() {
        assert!(same(&json!(300), &json!(300.0)));
        assert!(same(&json!({"a": [1, 2.5]}), &json!({"a": [1.0, 2.5]})));
        assert!(!same(&json!(1), &json!("1")));
    }

    fn with_headers(value: &str) -> Snapshot {
        let mut snap = snapshot();
        snap.routes[0]["dispatch_headers"] = json!({"X-Api-Key": value});
        snap
    }

    #[test]
    fn a_route_header_is_exported_as_a_secret_and_never_shown() {
        let mut stack = Stack::new("local");
        gateway::build(&with_headers("hdr-value-9"), &mut stack);
        let text = serde_json::to_string(&stack.objects.values().collect::<Vec<_>>()).unwrap();
        assert!(!text.contains("hdr-value-9"), "{text}");
        assert!(
            stack.key_vars.contains("GPT_5_OPENAI_PRODUCTION_X_API_KEY"),
            "{:?}",
            stack.key_vars
        );
        let project = project_from(
            &stack,
            &[("openai_base_url", "http://127.0.0.1:8151/openai/v1")],
        );
        let plan = build(&project, &with_headers("another-value")).unwrap();
        assert!(plan.actions.is_empty(), "{}", render(&plan));
        assert!(!render(&plan).contains("value"));
    }

    #[test]
    fn a_new_route_header_is_applied_with_its_secret() {
        let mut stack = Stack::new("local");
        gateway::build(&with_headers("v"), &mut stack);
        let project = project_from(
            &stack,
            &[("openai_base_url", "http://127.0.0.1:8151/openai/v1")],
        );
        let plan = build(&project, &snapshot()).unwrap();
        let Some(Action::UpdateRoute { fields, .. }) = plan.actions.first() else {
            panic!("{}", render(&plan));
        };
        let patch = patch_of(fields, Some(ROUTE_PATCHABLE));
        assert_eq!(
            patch["dispatch_headers"]["X-Api-Key"],
            json!("${secret.GPT_5_OPENAI_PRODUCTION_X_API_KEY}")
        );
        assert!(plan
            .key_vars_needed
            .contains("GPT_5_OPENAI_PRODUCTION_X_API_KEY"));
    }

    #[test]
    fn two_keys_never_share_a_secret_name() {
        let mut snap = snapshot();
        snap.credentials = vec![
            json!({"id": "a", "provider_slug": "openrouter", "label": "eu-west", "status": "active"}),
            json!({"id": "b", "provider_slug": "openrouter", "label": "eu_west", "status": "active"}),
        ];
        snap.routes.clear();
        let mut stack = Stack::new("local");
        gateway::build(&snap, &mut stack);
        let a = &stack.objects[&("credentials".to_string(), "openrouter.eu-west".to_string())]
            ["raw_value"];
        let b = &stack.objects[&("credentials".to_string(), "openrouter.eu_west".to_string())]
            ["raw_value"];
        assert_ne!(a, b);
        assert_eq!(stack.key_vars.len(), 2);
        let mut reversed = snap.clone();
        reversed.credentials.reverse();
        let mut again = Stack::new("local");
        gateway::build(&reversed, &mut again);
        assert_eq!(stack.key_vars, again.key_vars);
    }

    #[test]
    fn a_route_on_a_key_that_is_not_active_is_left_out_with_its_key() {
        let mut snap = snapshot();
        snap.credentials[0]["status"] = json!("disabled");
        let mut stack = Stack::new("local");
        gateway::build(&snap, &mut stack);
        let model = &stack.objects[&("models".to_string(), "gpt-5".to_string())];
        assert!(model.get("routes").is_none(), "{model}");
        assert!(
            stack
                .notes
                .iter()
                .any(|n| n.contains("via openai.production is left out")),
            "{:?}",
            stack.notes
        );
    }

    #[test]
    fn a_route_on_an_unknown_key_stops_the_plan_before_any_change() {
        let (mut project, _) = deployed();
        project
            .objects
            .remove(&("credentials".to_string(), "openai.production".to_string()));
        let mut empty = Snapshot::default();
        empty.set("plans", json!([]));
        let err = build(&project, &empty).unwrap_err();
        assert!(
            err.contains("models/gpt-5 route via openai.production"),
            "{err}"
        );
    }

    #[test]
    fn a_stopped_apply_records_what_it_did_so_no_false_conflict_follows() {
        let (mut project, trace) = deployed();
        project
            .objects
            .get_mut(&("plans".to_string(), "pro".to_string()))
            .unwrap()["name"] = json!("Pro 2");
        project
            .objects
            .get_mut(&("models".to_string(), "gpt-5".to_string()))
            .unwrap()["max_context_tokens"] = json!(64000);
        let plan = build_with(&project, &snapshot(), Some(&trace), false).unwrap();
        let ids: Vec<String> = plan.actions.iter().map(action_id).collect();
        assert_eq!(
            ids,
            vec!["models/gpt-5".to_string(), "plans/pro".to_string()]
        );
        let mut after = snapshot();
        after.models[0]["max_context_tokens"] = json!(64000);
        let mut live = Stack::live();
        gateway::build(&after, &mut live);
        let entries = trace_entries(
            &plan,
            &parts(&resolve_env(&project).unwrap()),
            &parts(&live.objects),
            1,
        );
        assert!(entries.contains_key("models/gpt-5"));
        assert!(!entries.contains_key("plans/pro"));
        let mut next = trace.clone();
        for (id, e) in &entries {
            next.insert(
                id.clone(),
                (
                    e["source"].as_str().unwrap().into(),
                    e["live"].as_str().unwrap().into(),
                ),
            );
        }
        let again = build_with(&project, &after, Some(&next), false).unwrap();
        assert!(again.conflicts.is_empty(), "{}", render(&again));
        assert_eq!(
            again.actions.iter().map(action_id).collect::<Vec<_>>(),
            vec!["plans/pro".to_string()]
        );
    }

    #[test]
    fn a_field_added_in_the_gateway_is_kept_and_reported() {
        let (project, trace) = deployed();
        let mut snap = snapshot();
        snap.plans[0]["description"] = json!("For the sales team");
        let plan = build_with(&project, &snap, Some(&trace), false).unwrap();
        assert!(plan.actions.is_empty());
        assert_eq!(plan.kept, vec!["plans/pro".to_string()]);
        assert!(!plan.record.contains(&"plans/pro".to_string()));
    }

    #[test]
    fn a_key_out_of_the_live_pool_stays_out() {
        let mut snap = snapshot();
        snap.credentials[0]["live_pool"] = json!(false);
        let mut stack = Stack::new("local");
        gateway::build(&snap, &mut stack);
        assert_eq!(
            stack.objects[&("credentials".to_string(), "openai.production".to_string())]
                ["live_pool"],
            json!(false)
        );
        let project = project_from(
            &stack,
            &[("openai_base_url", "http://127.0.0.1:8151/openai/v1")],
        );
        check_fields(&project, &editable_settings(&snapshot())).unwrap();
        let plan = build(&project, &snapshot()).unwrap();
        let Some(Action::Update { fields, .. }) = plan.actions.first() else {
            panic!("{}", render(&plan));
        };
        assert_eq!(
            patch_of(fields, Some(&["category", "live_pool"])),
            json!({"live_pool": false})
        );
    }

    #[test]
    fn a_header_secret_named_by_hand_is_not_a_change() {
        let mut stack = Stack::new("local");
        gateway::build(&with_headers("v"), &mut stack);
        let mut project = project_from(
            &stack,
            &[("openai_base_url", "http://127.0.0.1:8151/openai/v1")],
        );
        project
            .objects
            .get_mut(&("models".to_string(), "gpt-5".to_string()))
            .unwrap()["routes"][0]["dispatch_headers"]["X-Api-Key"] =
            json!("${secret.MY_OWN_NAME}");
        let trace = trace_of(&project, &with_headers("v"));
        let plan = build_with(&project, &with_headers("v"), Some(&trace), false).unwrap();
        assert!(
            plan.actions.is_empty() && plan.kept.is_empty(),
            "{}",
            render(&plan)
        );
        assert!(plan.key_vars_needed.is_empty());
    }
}
