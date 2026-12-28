pub mod gateway;
pub mod parse;
pub mod plan;
pub mod project;
pub mod yaml;

use std::collections::{BTreeMap, BTreeSet};
use std::net::IpAddr;
use std::path::{Path, PathBuf};

use serde_json::Value;

pub const FORMAT_VERSION: u32 = 1;

pub const KIND_DIRS: &[&str] = &["providers", "credentials", "tiers", "models", "plans"];

#[derive(Debug, Clone)]
pub struct Stack {
    pub environment: String,
    pub objects: BTreeMap<(String, String), Value>,
    pub env: BTreeMap<String, String>,
    pub key_vars: BTreeSet<String>,
    pub notes: Vec<String>,
    pub unknown: BTreeSet<(String, String)>,
    pub raw_urls: bool,
    pub secret_owners: BTreeMap<String, String>,
}

impl Stack {
    pub fn new(environment: &str) -> Self {
        Self {
            environment: environment.to_string(),
            objects: BTreeMap::new(),
            env: BTreeMap::new(),
            key_vars: BTreeSet::new(),
            notes: Vec::new(),
            unknown: BTreeSet::new(),
            raw_urls: false,
            secret_owners: BTreeMap::new(),
        }
    }

    pub fn live() -> Self {
        let mut stack = Self::new("live");
        stack.raw_urls = true;
        stack
    }

    pub fn put(&mut self, kind: &str, name: &str, body: Value) {
        self.objects
            .insert((kind.to_string(), name.to_string()), body);
    }

    pub fn put_single(&mut self, kind: &str, body: Value) {
        self.objects.insert((kind.to_string(), String::new()), body);
    }

    pub fn note(&mut self, note: String) {
        self.notes.push(note);
    }

    pub fn unknown_field(&mut self, kind: &str, field: &str) {
        self.unknown.insert((kind.to_string(), field.to_string()));
    }

    pub fn secret(&mut self, name: &str) -> String {
        self.key_vars.insert(name.to_string());
        format!("${{secret.{name}}}")
    }

    pub fn secret_for(&mut self, name: &str, owner: &str) -> String {
        let taken = self.secret_owners.get(name).is_some_and(|o| o != owner);
        let name = if taken {
            format!(
                "{name}_{}",
                crate::crypto::sha256_hex(owner.as_bytes())[..6].to_uppercase()
            )
        } else {
            name.to_string()
        };
        self.secret_owners.insert(name.clone(), owner.to_string());
        self.secret(&name)
    }

    pub fn environment_url(&mut self, var: &str, url: &str) -> String {
        if self.raw_urls || !is_environment_url(url) {
            return url.to_string();
        }
        let var = env_name(var);
        self.env.insert(var.clone(), url.to_string());
        format!("${{env.{var}}}")
    }
}

pub fn env_name(raw: &str) -> String {
    gateway::secret_name(raw).to_ascii_lowercase()
}

pub fn is_environment_url(url: &str) -> bool {
    let rest = url.split_once("://").map_or(url, |(_, r)| r);
    let authority = rest.split(['/', '?', '#']).next().unwrap_or_default();
    let host_port = authority.rsplit_once('@').map_or(authority, |(_, h)| h);
    let host = if let Some(inner) = host_port.strip_prefix('[') {
        inner.split(']').next().unwrap_or_default()
    } else {
        host_port.rsplit_once(':').map_or(host_port, |(h, _)| h)
    };
    let host = host.to_ascii_lowercase();
    if host.is_empty() {
        return false;
    }
    if let Ok(ip) = host.parse::<IpAddr>() {
        return match ip {
            IpAddr::V4(v4) => {
                v4.is_loopback() || v4.is_private() || v4.is_link_local() || v4.is_unspecified()
            }
            IpAddr::V6(v6) => {
                v6.is_loopback() || v6.is_unspecified() || (v6.segments()[0] & 0xfe00) == 0xfc00
            }
        };
    }
    host == "localhost"
        || host.ends_with(".localhost")
        || host.ends_with(".local")
        || host.ends_with(".internal")
        || host.ends_with(".lan")
        || !host.contains('.')
}

pub fn file_name(name: &str) -> String {
    name.chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() || "._-".contains(c) {
                c
            } else {
                '_'
            }
        })
        .collect()
}

pub fn object_path(kind: &str, name: &str) -> PathBuf {
    if name.is_empty() {
        PathBuf::from("stack").join(format!("{kind}.yaml"))
    } else {
        PathBuf::from("stack")
            .join(kind)
            .join(format!("{}.yaml", file_name(name)))
    }
}

#[derive(Debug, Default)]
pub struct WriteReport {
    pub created: Vec<PathBuf>,
    pub updated: Vec<PathBuf>,
    pub unchanged: usize,
    pub stale: Vec<PathBuf>,
    pub removed: Vec<PathBuf>,
}

pub fn render(stack: &Stack) -> Result<BTreeMap<PathBuf, String>, String> {
    let mut files = BTreeMap::new();
    let mut owners: BTreeMap<PathBuf, String> = BTreeMap::new();
    for ((kind, name), body) in &stack.objects {
        let path = object_path(kind, name);
        if let Some(other) = owners.insert(path.clone(), name.clone()) {
            return Err(format!(
                "{kind} `{other}` and `{name}` would both be written to {}; rename one of them",
                path.display()
            ));
        }
        files.insert(path, yaml::to_yaml(body));
    }
    let mut env = serde_json::Map::new();
    for (k, v) in &stack.env {
        env.insert(k.clone(), Value::String(v.clone()));
    }
    if !env.is_empty() {
        files.insert(
            PathBuf::from("env").join(format!("{}.yaml", file_name(&stack.environment))),
            yaml::to_yaml(&Value::Object(env)),
        );
    }
    let mut example = String::new();
    for s in &stack.key_vars {
        example.push_str(s);
        example.push_str("=\n");
    }
    files.insert(PathBuf::from(".env.example"), example);
    Ok(files)
}

fn single_secret(v: &Value) -> Option<&str> {
    let s = v.as_str()?;
    let inner = s.strip_prefix("${secret.")?.strip_suffix('}')?;
    (!inner.is_empty() && !inner.contains(['$', '{', '}'])).then_some(s)
}

fn keep_names(new: &mut Value, old: &Value, renamed: &mut Vec<(String, String)>) {
    match (new, old) {
        (n @ Value::String(_), o) => {
            if let (Some(was), Some(kept)) = (single_secret(n), single_secret(o)) {
                if was != kept {
                    renamed.push((was.to_string(), kept.to_string()));
                    *n = Value::String(kept.to_string());
                }
            }
        }
        (Value::Object(n), Value::Object(o)) => {
            for (k, v) in n.iter_mut() {
                if let Some(ov) = o.get(k) {
                    keep_names(v, ov, renamed);
                }
            }
        }
        (Value::Array(n), Value::Array(o)) => {
            for item in n.iter_mut() {
                let found = match item.get("credential").and_then(Value::as_str) {
                    Some(c) => o
                        .iter()
                        .find(|x| x.get("credential").and_then(Value::as_str) == Some(c)),
                    None => None,
                };
                if let Some(ov) = found {
                    keep_names(item, ov, renamed);
                }
            }
        }
        _ => {}
    }
}

fn keep_secret_names(dir: &Path, stack: &mut Stack) {
    let mut renamed = Vec::new();
    for ((kind, name), value) in stack.objects.iter_mut() {
        let Ok(raw) = std::fs::read_to_string(dir.join(object_path(kind, name))) else {
            continue;
        };
        if let Ok(old) = parse::parse_yaml(&raw) {
            keep_names(value, &old, &mut renamed);
        }
    }
    if renamed.is_empty() {
        return;
    }
    let mut used = BTreeSet::new();
    for value in stack.objects.values() {
        project::placeholders(value, "secret", &mut used);
    }
    let unwrap = |p: &str| {
        p.trim_start_matches("${secret.")
            .trim_end_matches('}')
            .to_string()
    };
    for (was, kept) in renamed {
        let was = unwrap(&was);
        if !used.contains(&was) {
            stack.key_vars.remove(&was);
        }
        stack.key_vars.insert(unwrap(&kept));
    }
}

pub fn write(dir: &Path, stack: &Stack, prune: bool) -> Result<WriteReport, String> {
    let mut stack = stack.clone();
    keep_secret_names(dir, &mut stack);
    let stack = &stack;
    let files = render(stack)?;
    remove_left_temp_files(dir);
    let mut report = WriteReport::default();
    for (rel, content) in &files {
        let path = dir.join(rel);
        let env_file = rel.starts_with("env");
        let merged = if env_file {
            merge_env_file(&path, stack)?
        } else {
            content.clone()
        };
        match std::fs::read_to_string(&path) {
            Ok(existing) if existing == merged => {
                report.unchanged += 1;
                continue;
            }
            Ok(_) => report.updated.push(rel.clone()),
            Err(_) => report.created.push(rel.clone()),
        }
        write_atomic(&path, &merged)?;
    }
    for kind in KIND_DIRS {
        let kind_dir = dir.join("stack").join(kind);
        let Ok(entries) = std::fs::read_dir(&kind_dir) else {
            continue;
        };
        let mut names: Vec<PathBuf> = entries
            .filter_map(Result::ok)
            .map(|e| e.path())
            .filter(|p| p.extension().is_some_and(|x| x == "yaml"))
            .collect();
        names.sort();
        for path in names {
            let rel = path.strip_prefix(dir).unwrap_or(&path).to_path_buf();
            if files.contains_key(&rel) {
                continue;
            }
            if prune {
                std::fs::remove_file(&path)
                    .map_err(|e| format!("Cannot remove {}: {e}", path.display()))?;
                report.removed.push(rel);
            } else {
                report.stale.push(rel);
            }
        }
    }
    ensure_gitignore(dir)?;
    let project = dir.join("tide.yaml");
    if !project.exists() {
        let name = dir
            .canonicalize()
            .ok()
            .and_then(|d| d.file_name().map(|n| n.to_string_lossy().to_string()))
            .unwrap_or_else(|| "project".into());
        let body = serde_json::json!({ "format": FORMAT_VERSION, "project": name });
        write_atomic(&project, &yaml::to_yaml(&body))?;
        report.created.push(PathBuf::from("tide.yaml"));
    }
    Ok(report)
}

fn merge_env_file(path: &Path, stack: &Stack) -> Result<String, String> {
    let mut values = match std::fs::read_to_string(path) {
        Ok(raw) => parse_flat_yaml(&raw).map_err(|e| format!("{}: {e}", path.display()))?,
        Err(_) => BTreeMap::new(),
    };
    for (k, v) in &stack.env {
        values.insert(k.clone(), v.clone());
    }
    let mut map = serde_json::Map::new();
    for (k, v) in values {
        map.insert(k, Value::String(v));
    }
    Ok(yaml::to_yaml(&Value::Object(map)))
}

pub fn parse_flat_yaml(raw: &str) -> Result<BTreeMap<String, String>, String> {
    let mut out = BTreeMap::new();
    for (i, line) in raw.lines().enumerate() {
        let trimmed = line.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        if line.starts_with([' ', '\t', '-']) {
            return Err(format!(
                "line {}: only `name: value` lines are read here",
                i + 1
            ));
        }
        let Some((key, value)) = line.split_once(':') else {
            return Err(format!("line {}: expected `name: value`", i + 1));
        };
        let value = value.trim();
        let value = if value.starts_with('"') {
            serde_json::from_str::<String>(value).map_err(|e| format!("line {}: {e}", i + 1))?
        } else {
            value.to_string()
        };
        out.insert(key.trim().to_string(), value);
    }
    Ok(out)
}

fn ensure_gitignore(dir: &Path) -> Result<(), String> {
    let path = dir.join(".gitignore");
    let existing = std::fs::read_to_string(&path).unwrap_or_default();
    let lines: BTreeSet<&str> = existing.lines().map(str::trim).collect();
    let missing: Vec<&str> = [".env", ".env.*", "!.env.example", ".tide/"]
        .into_iter()
        .filter(|l| !lines.contains(l))
        .collect();
    if missing.is_empty() {
        return Ok(());
    }
    let mut next = existing.clone();
    if !next.is_empty() && !next.ends_with('\n') {
        next.push('\n');
    }
    for l in missing {
        next.push_str(l);
        next.push('\n');
    }
    write_atomic(&path, &next)
}

fn write_atomic(path: &Path, content: &str) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent)
            .map_err(|e| format!("Cannot create {}: {e}", parent.display()))?;
    }
    let tmp = path.with_extension(format!("tmp-{}", std::process::id()));
    let written = std::fs::write(&tmp, content)
        .map_err(|e| format!("Cannot write {}: {e}", tmp.display()))
        .and_then(|_| {
            std::fs::rename(&tmp, path).map_err(|e| format!("Cannot write {}: {e}", path.display()))
        });
    if written.is_err() {
        let _ = std::fs::remove_file(&tmp);
    }
    written
}

fn is_temp_file(name: &str) -> bool {
    name.rsplit_once(".tmp-")
        .is_some_and(|(_, pid)| !pid.is_empty() && pid.bytes().all(|b| b.is_ascii_digit()))
}

fn remove_left_temp_files(dir: &Path) {
    let mut dirs = vec![dir.to_path_buf(), dir.join("env")];
    dirs.extend(KIND_DIRS.iter().map(|k| dir.join("stack").join(k)));
    for d in dirs {
        let Ok(entries) = std::fs::read_dir(&d) else {
            continue;
        };
        for entry in entries.flatten() {
            let name = entry.file_name();
            if entry.file_type().is_ok_and(|t| t.is_file()) && is_temp_file(&name.to_string_lossy())
            {
                let _ = std::fs::remove_file(entry.path());
            }
        }
    }
}

#[derive(Debug)]
pub struct CallError {
    pub message: String,
    pub status: Option<u16>,
    pub body: Value,
    pub unknown: bool,
}

const ATTEMPTS: u32 = 6;
pub const LOCK_HEADER: &str = "Stack-Lock";
const LOCK_CHECKED_HEADER: &str = "Stack-Lock-Checked";
const MAX_WAIT: std::time::Duration = std::time::Duration::from_secs(60);

fn wait_for(attempt: u32, retry_after: Option<&str>) -> std::time::Duration {
    let backoff = std::time::Duration::from_millis(500u64 << attempt.min(4));
    retry_after
        .and_then(|v| v.trim().parse::<u64>().ok())
        .map(std::time::Duration::from_secs)
        .unwrap_or(backoff)
        .min(MAX_WAIT)
}

fn reason_of(text: &str) -> String {
    serde_json::from_str::<Value>(text)
        .ok()
        .and_then(|v| {
            v.get("error")
                .and_then(|e| e.get("message").or(Some(e)))
                .or_else(|| v.get("detail"))
                .or_else(|| v.get("message"))
                .map(|m| {
                    m.as_str()
                        .map(str::to_string)
                        .unwrap_or_else(|| m.to_string())
                })
        })
        .unwrap_or_else(|| text.chars().take(200).collect())
}

pub async fn call(
    http: &reqwest::Client,
    method: reqwest::Method,
    url: &str,
    label: &str,
    admin_key: &str,
    body: Option<&Value>,
    idempotent: bool,
) -> Result<Value, CallError> {
    call_held(http, method, url, label, admin_key, body, idempotent, None).await
}

#[allow(clippy::too_many_arguments)]
pub async fn call_held(
    http: &reqwest::Client,
    method: reqwest::Method,
    url: &str,
    label: &str,
    admin_key: &str,
    body: Option<&Value>,
    idempotent: bool,
    holder: Option<&str>,
) -> Result<Value, CallError> {
    let mut attempt = 0;
    loop {
        let mut req = http.request(method.clone(), url).bearer_auth(admin_key);
        if let Some(holder) = holder {
            req = req.header(LOCK_HEADER, holder);
        }
        if let Some(b) = body {
            req = req.json(b);
        }
        let fail = |message: String, status: Option<u16>, body: Value, unknown: bool| CallError {
            message,
            status,
            body,
            unknown,
        };
        let res = match req.send().await {
            Ok(res) => res,
            Err(e) => {
                let retry = e.is_connect() || idempotent;
                if retry && attempt + 1 < ATTEMPTS {
                    tokio::time::sleep(wait_for(attempt, None)).await;
                    attempt += 1;
                    continue;
                }
                return Err(fail(
                    format!("{label} failed: {e}"),
                    None,
                    Value::Null,
                    !e.is_connect(),
                ));
            }
        };
        let status = res.status();
        let checked = res.headers().contains_key(LOCK_CHECKED_HEADER);
        let retry_after = res
            .headers()
            .get(reqwest::header::RETRY_AFTER)
            .and_then(|v| v.to_str().ok())
            .map(str::to_string);
        let text = res.text().await.unwrap_or_default();
        let code = status.as_u16();
        let busy = code == 429;
        let unreachable = matches!(code, 502..=504);
        if (busy || (unreachable && idempotent)) && attempt + 1 < ATTEMPTS {
            tokio::time::sleep(wait_for(attempt, retry_after.as_deref())).await;
            attempt += 1;
            continue;
        }
        let parsed = serde_json::from_str::<Value>(&text).unwrap_or(Value::Null);
        if code == 401 || code == 403 {
            return Err(fail(
                format!("{label}: the gateway refused the admin key ({status})"),
                Some(code),
                parsed,
                false,
            ));
        }
        if !status.is_success() {
            return Err(fail(
                format!("{label}: {status}: {}", reason_of(&text)),
                Some(code),
                parsed,
                unreachable && !idempotent,
            ));
        }
        let write = !matches!(method, reqwest::Method::GET | reqwest::Method::HEAD);
        let lock_route = url.trim_end_matches('/').ends_with("/admin/stack/lock");
        if holder.is_some() && write && !checked && !lock_route {
            return Err(fail(
                format!("{label}: the gateway did not check this apply's hold, so another apply could run at the same time; this gateway is older than the hold or does not pass the {LOCK_HEADER} header on. Stopped."),
                Some(code),
                Value::Null,
                false,
            ));
        }
        if text.trim().is_empty() {
            return Ok(Value::Null);
        }
        return serde_json::from_str(&text).map_err(|_| {
            fail(
                format!(
                    "{label}: the answer is not JSON ({}); is a proxy or a login page in front of the gateway?",
                    text.trim().chars().take(60).collect::<String>()
                ),
                Some(code),
                Value::Null,
                !idempotent,
            )
        });
    }
}

pub async fn fetch_gateway(
    http: &reqwest::Client,
    gateway_url: &str,
    admin_key: &str,
) -> Result<gateway::Snapshot, String> {
    let base = gateway_url.trim_end_matches('/');
    let mut snapshot = gateway::Snapshot::default();
    for (part, path) in gateway::ENDPOINTS {
        let body = call(
            http,
            reqwest::Method::GET,
            &format!("{base}{path}"),
            &format!("GET {path}"),
            admin_key,
            None,
            true,
        )
        .await
        .map_err(|e| e.message)?;
        if !(body.is_object() || body.is_array()) {
            return Err(format!("GET {path}: the gateway answered no list"));
        }
        snapshot.set(part, body);
    }
    Ok(snapshot)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_export_removes_what_a_killed_one_left_behind() {
        let dir = std::env::temp_dir().join(format!("tide-tmp-{}", std::process::id()));
        let plans = dir.join("stack/plans");
        std::fs::create_dir_all(&plans).unwrap();
        std::fs::write(plans.join("pro.tmp-4242"), "half").unwrap();
        std::fs::write(plans.join("notes.tmp-draft"), "mine").unwrap();
        remove_left_temp_files(&dir);
        assert!(!plans.join("pro.tmp-4242").exists());
        assert!(plans.join("notes.tmp-draft").exists());
        std::fs::remove_dir_all(&dir).unwrap();
    }

    fn scripted(
        answers: Vec<&'static str>,
    ) -> (String, std::sync::Arc<std::sync::atomic::AtomicUsize>) {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let url = format!("http://{}", listener.local_addr().unwrap());
        let hits = std::sync::Arc::new(std::sync::atomic::AtomicUsize::new(0));
        let seen = hits.clone();
        std::thread::spawn(move || {
            for answer in answers {
                let Ok((mut conn, _)) = listener.accept() else {
                    return;
                };
                let mut buf = [0u8; 8192];
                let _ = conn.read(&mut buf);
                seen.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
                if answer == "DROP" {
                    continue;
                }
                let _ = conn.write_all(answer.as_bytes());
            }
        });
        (url, hits)
    }

    fn reply(status: &str, extra: &str, body: &str) -> &'static str {
        Box::leak(
            format!(
                "HTTP/1.1 {status}\r\nContent-Length: {}\r\nConnection: close\r\n{extra}\r\n{body}",
                body.len()
            )
            .into_boxed_str(),
        )
    }

    fn run<T>(f: impl std::future::Future<Output = T>) -> T {
        tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .unwrap()
            .block_on(f)
    }

    #[test]
    fn a_busy_or_unreachable_gateway_is_retried_and_its_retry_after_honoured() {
        let (url, hits) = scripted(vec![
            reply("502 Bad Gateway", "", ""),
            reply("429 Too Many Requests", "Retry-After: 0\r\n", ""),
            "DROP",
            reply("200 OK", "Content-Type: application/json\r\n", "{\"ok\":1}"),
        ]);
        let http = reqwest::Client::new();
        let got = run(call(
            &http,
            reqwest::Method::GET,
            &format!("{url}/x"),
            "GET /x",
            "k",
            None,
            true,
        ))
        .unwrap();
        assert_eq!(got, serde_json::json!({"ok": 1}));
        assert_eq!(hits.load(std::sync::atomic::Ordering::SeqCst), 4);
    }

    #[test]
    fn a_create_whose_answer_is_lost_is_not_blindly_sent_again() {
        let (url, hits) = scripted(vec![reply("502 Bad Gateway", "", "")]);
        let http = reqwest::Client::new();
        let err = run(call(
            &http,
            reqwest::Method::POST,
            &format!("{url}/x"),
            "POST /x",
            "k",
            Some(&serde_json::json!({})),
            false,
        ))
        .unwrap_err();
        assert!(err.unknown, "{err:?}");
        assert_eq!(hits.load(std::sync::atomic::Ordering::SeqCst), 1);
        let (url, _) = scripted(vec![
            reply("429 Too Many Requests", "Retry-After: 0\r\n", ""),
            reply("200 OK", "", "{}"),
        ]);
        assert!(run(call(
            &http,
            reqwest::Method::POST,
            &format!("{url}/x"),
            "POST /x",
            "k",
            Some(&serde_json::json!({})),
            false
        ))
        .is_ok());
    }

    #[test]
    fn a_renewal_is_itself_the_check_of_the_hold() {
        let (url, _) = scripted(vec![reply("200 OK", "", "{}")]);
        let http = reqwest::Client::new();
        let got = run(call_held(
            &http,
            reqwest::Method::POST,
            &format!("{url}/admin/stack/lock"),
            "POST /admin/stack/lock",
            "k",
            Some(&serde_json::json!({"renew": true})),
            true,
            Some("ab"),
        ));
        assert!(got.is_ok(), "{got:?}");
    }

    #[test]
    fn a_held_write_the_gateway_did_not_check_stops() {
        let (url, _) = scripted(vec![reply("200 OK", "", "{}")]);
        let http = reqwest::Client::new();
        let err = run(call_held(
            &http,
            reqwest::Method::PUT,
            &format!("{url}/x"),
            "PUT /x",
            "k",
            Some(&serde_json::json!({})),
            true,
            Some("ab"),
        ))
        .unwrap_err();
        assert!(err.message.contains("did not check"), "{err:?}");
        let (url, _) = scripted(vec![reply("200 OK", "Stack-Lock-Checked: 1\r\n", "{}")]);
        assert!(run(call_held(
            &http,
            reqwest::Method::PUT,
            &format!("{url}/x"),
            "PUT /x",
            "k",
            Some(&serde_json::json!({})),
            true,
            Some("ab")
        ))
        .is_ok());
        let (url, _) = scripted(vec![reply("200 OK", "", "{}")]);
        assert!(run(call_held(
            &http,
            reqwest::Method::GET,
            &format!("{url}/x"),
            "GET /x",
            "k",
            None,
            true,
            Some("ab")
        ))
        .is_ok());
    }

    #[test]
    fn a_page_that_is_not_json_is_an_error_not_an_empty_gateway() {
        let (url, _) = scripted(vec![reply(
            "200 OK",
            "Content-Type: text/html\r\n",
            "<html>Sign in</html>",
        )]);
        let http = reqwest::Client::new();
        let err = run(fetch_gateway(&http, &url, "k")).unwrap_err();
        assert!(err.contains("not JSON") && err.contains("proxy"), "{err}");
    }

    #[test]
    fn a_key_keeps_its_secret_name_when_a_look_alike_key_is_added_later() {
        let dir = std::env::temp_dir().join(format!("tide-lookalike-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let key = |label: &str| serde_json::json!({"id": label, "provider_slug": "openrouter", "label": label, "status": "active"});
        let mut snap = gateway::Snapshot::default();
        snap.credentials = vec![key("eu-west")];
        let mut first = Stack::new("local");
        gateway::build(&snap, &mut first);
        write(&dir, &first, false).unwrap();
        snap.credentials.push(key("eu_west"));
        let mut second = Stack::new("local");
        gateway::build(&snap, &mut second);
        write(&dir, &second, false).unwrap();
        let read =
            |f: &str| std::fs::read_to_string(dir.join("stack/credentials").join(f)).unwrap();
        assert!(read("openrouter.eu-west.yaml").contains("${secret.OPENROUTER_EU_WEST_KEY}"));
        assert!(!read("openrouter.eu_west.yaml").contains("${secret.OPENROUTER_EU_WEST_KEY}"));
        let example = std::fs::read_to_string(dir.join(".env.example")).unwrap();
        assert_eq!(example.lines().count(), 2, "{example}");
        assert!(example.contains("OPENROUTER_EU_WEST_KEY=\n"));
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn a_secret_named_by_hand_keeps_its_name_on_the_next_export() {
        let dir = std::env::temp_dir().join(format!("tide-names-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let mut stack = Stack::new("local");
        let key = stack.secret("OPENAI_MAIN_KEY");
        let header = stack.secret("GPT_OPENAI_MAIN_X_TEAM");
        stack.put(
            "credentials",
            "openai.main",
            serde_json::json!({"provider_slug": "openai", "label": "main", "raw_value": key}),
        );
        stack.put("models", "gpt", serde_json::json!({"alias": "gpt", "routes": [{"credential": "openai.main", "dispatch_headers": {"X-Team": header}}]}));
        write(&dir, &stack, false).unwrap();
        let model = dir.join("stack/models/gpt.yaml");
        let cred = dir.join("stack/credentials/openai.main.yaml");
        std::fs::write(
            &model,
            std::fs::read_to_string(&model)
                .unwrap()
                .replace("GPT_OPENAI_MAIN_X_TEAM", "TEAM_HEADER"),
        )
        .unwrap();
        std::fs::write(
            &cred,
            std::fs::read_to_string(&cred)
                .unwrap()
                .replace("OPENAI_MAIN_KEY", "MY_OPENAI"),
        )
        .unwrap();
        let report = write(&dir, &stack, false).unwrap();
        assert!(
            !report.updated.iter().any(|p| p.starts_with("stack")),
            "{:?}",
            report.updated
        );
        let example = std::fs::read_to_string(dir.join(".env.example")).unwrap();
        assert_eq!(example, "MY_OPENAI=\nTEAM_HEADER=\n");
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn every_environment_key_file_is_ignored_by_git_but_the_example() {
        let dir = std::env::temp_dir().join(format!("tide-ignore-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(dir.join(".gitignore"), "node_modules/\n").unwrap();
        ensure_gitignore(&dir).unwrap();
        let git = |args: &[&str]| {
            std::process::Command::new("git")
                .arg("-C")
                .arg(&dir)
                .args(args)
                .output()
        };
        if git(&["init", "-q"]).is_ok_and(|o| o.status.success()) {
            for (file, ignored) in [
                (".env", true),
                (".env.local", true),
                (".env.staging", true),
                (".env.production", true),
                (".env.example", false),
                ("tide.yaml", false),
            ] {
                let out = git(&["check-ignore", "-q", file]).unwrap();
                assert_eq!(out.status.success(), ignored, "{file}");
            }
        }
        let text = std::fs::read_to_string(dir.join(".gitignore")).unwrap();
        assert!(text.starts_with("node_modules/\n"));
        ensure_gitignore(&dir).unwrap();
        assert_eq!(
            std::fs::read_to_string(dir.join(".gitignore")).unwrap(),
            text
        );
        std::fs::remove_dir_all(&dir).unwrap();
    }
    use serde_json::json;

    #[test]
    fn local_and_private_addresses_belong_to_an_environment() {
        for url in [
            "http://127.0.0.1:11434/v1",
            "http://localhost:1234",
            "http://[::1]:8000/v1",
            "http://10.0.0.4/v1",
            "http://192.168.1.20:8080",
            "http://172.20.0.3:11434",
            "http://ollama:11434/v1",
            "http://host.docker.internal:11434",
            "http://gpu.lan:8000",
            "http://user:pw@127.0.0.1:9/x",
        ] {
            assert!(is_environment_url(url), "{url}");
        }
        for url in [
            "https://api.openai.com/v1",
            "https://generativelanguage.googleapis.com/v1beta/openai",
            "http://8.8.8.8/v1",
            "https://172.32.0.1/v1",
        ] {
            assert!(!is_environment_url(url), "{url}");
        }
    }

    fn sample() -> Stack {
        let mut stack = Stack::new("local");
        stack.put("plans", "pro", json!({"id": "pro", "name": "Pro"}));
        stack.put("models", "openai/gpt-5", json!({"alias": "openai/gpt-5"}));
        stack.put_single("gateway", json!({"settings": {"cache_enabled": true}}));
        let url = stack.environment_url("ollama_base_url", "http://127.0.0.1:11434/v1");
        assert_eq!(url, "${env.ollama_base_url}");
        stack.secret("OPENAI_PRODUCTION_KEY");
        stack
    }

    fn tmp(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("tide-stack-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn export_writes_one_file_per_object_then_nothing_when_run_again() {
        let dir = tmp("write");
        let first = write(&dir, &sample(), false).unwrap();
        let mut created: Vec<String> = first
            .created
            .iter()
            .map(|p| p.display().to_string())
            .collect();
        created.sort();
        assert_eq!(
            created,
            vec![
                ".env.example",
                "env/local.yaml",
                "stack/gateway.yaml",
                "stack/models/openai_gpt-5.yaml",
                "stack/plans/pro.yaml",
                "tide.yaml"
            ]
        );
        assert_eq!(
            std::fs::read_to_string(dir.join("stack/plans/pro.yaml")).unwrap(),
            "id: pro\nname: Pro\n"
        );
        assert_eq!(
            std::fs::read_to_string(dir.join(".env.example")).unwrap(),
            "OPENAI_PRODUCTION_KEY=\n"
        );
        assert_eq!(
            std::fs::read_to_string(dir.join(".gitignore")).unwrap(),
            ".env\n.env.*\n!.env.example\n.tide/\n"
        );
        assert!(std::fs::read_to_string(dir.join("tide.yaml"))
            .unwrap()
            .starts_with("format: 1\nproject: "));
        let again = write(&dir, &sample(), false).unwrap();
        assert!(
            again.created.is_empty() && again.updated.is_empty(),
            "{again:?}"
        );
        assert_eq!(again.unchanged, 5);
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn an_object_gone_from_the_gateway_is_listed_and_removed_only_with_prune() {
        let dir = tmp("prune");
        write(&dir, &sample(), false).unwrap();
        std::fs::write(dir.join("stack/plans/old.yaml"), "id: old\n").unwrap();
        let kept = write(&dir, &sample(), false).unwrap();
        assert_eq!(kept.stale, vec![PathBuf::from("stack/plans/old.yaml")]);
        assert!(dir.join("stack/plans/old.yaml").exists());
        let pruned = write(&dir, &sample(), true).unwrap();
        assert_eq!(pruned.removed, vec![PathBuf::from("stack/plans/old.yaml")]);
        assert!(!dir.join("stack/plans/old.yaml").exists());
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn values_someone_added_to_an_env_file_are_kept() {
        let dir = tmp("env");
        std::fs::create_dir_all(dir.join("env")).unwrap();
        std::fs::write(
            dir.join("env/local.yaml"),
            "public_url: \"https://x.test\"\nollama_base_url: http://old\n",
        )
        .unwrap();
        std::fs::write(dir.join(".gitignore"), "node_modules").unwrap();
        write(&dir, &sample(), false).unwrap();
        let env =
            parse_flat_yaml(&std::fs::read_to_string(dir.join("env/local.yaml")).unwrap()).unwrap();
        assert_eq!(env["public_url"], "https://x.test");
        assert_eq!(env["ollama_base_url"], "http://127.0.0.1:11434/v1");
        assert_eq!(
            std::fs::read_to_string(dir.join(".gitignore")).unwrap(),
            "node_modules\n.env\n.env.*\n!.env.example\n.tide/\n"
        );
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn two_names_that_land_on_the_same_file_are_refused() {
        let mut stack = Stack::new("local");
        stack.put("models", "a/b", json!({}));
        stack.put("models", "a_b", json!({}));
        assert!(render(&stack)
            .unwrap_err()
            .contains("would both be written"));
    }
}
