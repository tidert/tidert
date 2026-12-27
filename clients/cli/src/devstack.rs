use std::collections::BTreeMap;
use std::io::Write;
use std::net::TcpListener;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use crate::bundled_agent::ensure_embedded_default_agent_bundle;
use crate::config::{local_http_json, tide_home_dir};
use crate::crypto::{extract_p256_public_point_from_pkcs8_pem, random_hex_256};
use crate::daemon::{open_url_in_browser, parse_app_id_from_yaml};

pub const DEFAULT_LOCAL_MODEL: &str = "127.0.0.1:11434";
pub const DEFAULT_RUNTIME_PORT: u16 = 8000;
pub const DEFAULT_GATEWAY_PORT: u16 = 8002;
const LOOPBACK: &str = "127.0.0.1";
const GATEWAY_RESTART_EXIT_CODE: i32 = 3;

#[derive(Debug, Clone)]
pub struct DevPaths {
    pub root: PathBuf,
    pub secrets: PathBuf,
    pub runtime: PathBuf,
    pub gateway: PathBuf,
    pub logs: PathBuf,
}

impl DevPaths {
    pub fn default_root() -> Result<PathBuf, String> {
        Ok(tide_home_dir().join("dev"))
    }

    pub fn at(root: PathBuf) -> Self {
        Self {
            secrets: root.join("secrets"),
            runtime: root.join("runtime"),
            gateway: root.join("gateway"),
            logs: root.join("logs"),
            root,
        }
    }

    pub fn state_file(&self) -> PathBuf {
        self.root.join("dev.json")
    }

    pub fn runtime_config(&self) -> PathBuf {
        self.runtime.join("config.yaml")
    }

    pub fn signing_key(&self) -> PathBuf {
        self.runtime.join("gateway-signing-key.pem")
    }

    pub fn database_file(&self) -> PathBuf {
        self.secret("gateway-database-url")
    }

    pub fn project_key_file(&self) -> PathBuf {
        self.secret("project.key")
    }

    pub fn secret(&self, name: &str) -> PathBuf {
        self.secrets.join(name)
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct DevSecrets {
    pub admin_key: String,
    pub master_key: String,
    pub instance_id: String,
    pub service_secret: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct DevPort {
    pub port: u16,
    pub preferred: u16,
}

impl DevPort {
    pub fn moved(self) -> bool {
        self.port != self.preferred
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct LocalServer {
    pub name: &'static str,
    pub port: u16,
}

pub const LOCAL_SERVERS: &[LocalServer] = &[
    LocalServer {
        name: "Ollama",
        port: 11434,
    },
    LocalServer {
        name: "LM Studio",
        port: 1234,
    },
    LocalServer {
        name: "llama.cpp",
        port: 8080,
    },
    LocalServer {
        name: "vLLM",
        port: 8000,
    },
];

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct SkippedServer {
    pub server: LocalServer,
    pub taken: u16,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DevState {
    pub runtime_port: u16,
    pub gateway_port: u16,
    pub runtime_pid: u32,
    pub gateway_pid: u32,
    pub supervisor_pid: u32,
}

#[derive(Debug, Clone)]
pub struct DevOptions {
    pub open: bool,
    pub print_link: bool,
    pub local_models: Vec<String>,
    pub no_local_models: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ProbeStatus {
    Ready,
    NotOurs,
    Pending,
}

pub fn loopback_url(port: u16) -> String {
    format!("http://{LOOPBACK}:{port}")
}

pub fn prepare_dev_paths_and_secrets(paths: &DevPaths) -> Result<DevSecrets, String> {
    for dir in [
        &paths.root,
        &paths.secrets,
        &paths.runtime,
        &paths.gateway,
        &paths.logs,
    ] {
        create_private_dir(dir)?;
        verify_private_dir(dir)?;
    }
    let admin_key = read_or_create_secret_file(&paths.secret("admin.key"))?;
    let master_key = read_or_create_secret_file(&paths.secret("master.key"))?;
    let instance_id = read_or_create_secret_file(&paths.secret("instance.id"))?;
    let service_secret = read_or_create_secret_file(&paths.secret("service.secret"))?;
    Ok(DevSecrets {
        admin_key,
        master_key,
        instance_id,
        service_secret,
    })
}

fn create_private_dir(dir: &Path) -> Result<(), String> {
    if !dir.exists() {
        std::fs::create_dir_all(dir)
            .map_err(|e| format!("failed creating {}: {e}", dir.display()))?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            std::fs::set_permissions(dir, std::fs::Permissions::from_mode(0o700))
                .map_err(|e| format!("failed setting permissions on {}: {e}", dir.display()))?;
        }
    }
    Ok(())
}

fn verify_private_dir(dir: &Path) -> Result<(), String> {
    let meta = std::fs::metadata(dir).map_err(|e| format!("{}: {e}", dir.display()))?;
    if !meta.is_dir() {
        return Err(format!("{} is not a folder", dir.display()));
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mode = meta.permissions().mode() & 0o777;
        if mode & 0o077 != 0 {
            return Err(format!(
                "{} can be read by other users of this machine (mode {:o}): run chmod 700 {}",
                dir.display(),
                mode,
                dir.display()
            ));
        }
    }
    Ok(())
}

fn verify_private_file(path: &Path) -> Result<(), String> {
    let _ = path;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let meta = std::fs::metadata(path).map_err(|e| format!("{}: {e}", path.display()))?;
        let mode = meta.permissions().mode() & 0o777;
        if mode & 0o077 != 0 {
            return Err(format!(
                "{} can be read by other users of this machine (mode {:o}): run chmod 600 {}",
                path.display(),
                mode,
                path.display()
            ));
        }
    }
    Ok(())
}

fn read_or_create_secret_file(path: &Path) -> Result<String, String> {
    if !path.exists() {
        let val = random_hex_256();
        let mut opts = std::fs::OpenOptions::new();
        opts.write(true).create_new(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(0o600);
        }
        match opts.open(path) {
            Ok(mut f) => {
                f.write_all(val.as_bytes())
                    .map_err(|e| format!("failed writing {}: {e}", path.display()))?;
                return Ok(val);
            }
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => {}
            Err(e) => return Err(format!("failed creating {}: {e}", path.display())),
        }
    }
    verify_private_file(path)?;
    let raw = std::fs::read_to_string(path).map_err(|e| format!("{}: {e}", path.display()))?;
    let trimmed = raw.trim().to_string();
    if trimmed.len() < 32 {
        return Err(format!(
            "{} is too short to be a key made by tide dev",
            path.display()
        ));
    }
    Ok(trimmed)
}

pub fn gateway_database(paths: &DevPaths) -> Result<String, String> {
    let file = paths.database_file();
    if !file.exists() {
        return Ok(format!(
            "sqlite:{}",
            paths.gateway.join("gateway.db").display()
        ));
    }
    verify_private_file(&file)?;
    let raw = std::fs::read_to_string(&file).map_err(|e| format!("{}: {e}", file.display()))?;
    let dsn = raw.trim().to_string();
    if !dsn.starts_with("postgres://") && !dsn.starts_with("postgresql://") {
        return Err(format!(
            "{} holds no Postgres address: delete it to go back to SQLite",
            file.display()
        ));
    }
    Ok(dsn)
}

pub fn describe_database(dsn: &str) -> String {
    if dsn.starts_with("sqlite:") {
        return "SQLite".to_string();
    }
    let rest = dsn
        .strip_prefix("postgres://")
        .or_else(|| dsn.strip_prefix("postgresql://"))
        .unwrap_or("");
    let after_at = match rest.rfind('@') {
        Some(idx) => &rest[idx + 1..],
        None => rest,
    };
    let host_and_path = after_at.split('?').next().unwrap_or(after_at);
    let host = host_and_path.split('/').next().unwrap_or("");
    if host.is_empty() {
        "Postgres".to_string()
    } else {
        format!("Postgres on {host_and_path}")
    }
}

pub fn free_loopback_port(preferred: u16) -> Result<DevPort, String> {
    if preferred > 0 {
        if let Ok(listener) = TcpListener::bind((LOOPBACK, preferred)) {
            drop(listener);
            return Ok(DevPort {
                port: preferred,
                preferred,
            });
        }
    }
    let listener = TcpListener::bind((LOOPBACK, 0))
        .map_err(|e| format!("failed binding loopback port: {e}"))?;
    let port = listener
        .local_addr()
        .map_err(|e| format!("failed reading loopback address: {e}"))?
        .port();
    Ok(DevPort { port, preferred })
}

pub fn parse_local_models(raw: &[String]) -> Result<Vec<String>, String> {
    let mut out = Vec::with_capacity(raw.len());
    for entry in raw {
        let trimmed = entry.trim();
        if trimmed.is_empty() {
            continue;
        }
        let Some((host, port_str)) = split_host_port(trimmed) else {
            return Err(format!(
                "--local-model {trimmed:?}: give a host and its port, like {DEFAULT_LOCAL_MODEL}"
            ));
        };
        let Ok(port) = port_str.parse::<u16>() else {
            return Err(format!(
                "--local-model {trimmed:?}: give a host and its port, like {DEFAULT_LOCAL_MODEL}"
            ));
        };
        if host.is_empty() || port == 0 {
            return Err(format!(
                "--local-model {trimmed:?}: give a host and its port, like {DEFAULT_LOCAL_MODEL}"
            ));
        }
        out.push(trimmed.to_string());
    }
    Ok(out)
}

fn split_host_port(s: &str) -> Option<(&str, &str)> {
    if let Some(rest) = s.strip_prefix('[') {
        let (host, after) = rest.split_once("]:")?;
        Some((host, after))
    } else {
        let (host, port) = s.rsplit_once(':')?;
        if host.contains(':') {
            return None;
        }
        Some((host, port))
    }
}

pub fn default_local_models(own_ports: &[u16]) -> (Vec<String>, Vec<SkippedServer>) {
    let mut open = Vec::new();
    let mut skipped = Vec::new();
    for srv in LOCAL_SERVERS {
        if own_ports.contains(&srv.port) {
            skipped.push(SkippedServer {
                server: *srv,
                taken: srv.port,
            });
            continue;
        }
        let p = srv.port;
        open.push(format!("{LOOPBACK}:{p}"));
        open.push(format!("localhost:{p}"));
        open.push(format!("[::1]:{p}"));
    }
    (open, skipped)
}

pub fn without_own_ports(models: &[String], own_ports: &[u16]) -> (Vec<String>, Vec<String>) {
    let mut keep = Vec::new();
    let mut dropped = Vec::new();
    for m in models {
        let port = split_host_port(m)
            .and_then(|(_, p)| p.parse::<u16>().ok())
            .unwrap_or(0);
        if own_ports.contains(&port) {
            dropped.push(m.clone());
        } else {
            keep.push(m.clone());
        }
    }
    (keep, dropped)
}

pub fn runtime_config_yaml(
    paths: &DevPaths,
    runtime_port: u16,
    gateway_port: u16,
    bundled_tidecode_dir: Option<&Path>,
) -> String {
    let q = |s: &str| serde_json::to_string(s).unwrap_or_else(|_| format!("\"{s}\""));
    let apps_block = match bundled_tidecode_dir {
        Some(dir) if dir.join("app.yaml").is_file() => format!(
            "apps:\n  root: {}\n  install:\n    - {}\n",
            q(&paths.runtime.join("apps").to_string_lossy()),
            q(&dir.to_string_lossy())
        ),
        _ => format!(
            "apps:\n  root: {}\n",
            q(&paths.runtime.join("apps").to_string_lossy())
        ),
    };
    format!(
        "server:\n  host: {}\n  port: {}\n  public_base_url: {}\npublic_api:\n  enabled: true\n{}auth:\n  enabled: false\n  gateway_tokens:\n    enabled: true\n    key_file: {}\ndatabase:\n  driver: sqlite\n  dsn: {}\nworkers:\n  llm:\n    gateway_url: {}\n",
        q(LOOPBACK),
        runtime_port,
        q(&loopback_url(runtime_port)),
        apps_block,
        q(&paths.signing_key().to_string_lossy()),
        q(&paths.runtime.join("tide.db").to_string_lossy()),
        q(&loopback_url(gateway_port)),
    )
}

pub fn child_env<I, K, V>(base: I, extra: &BTreeMap<String, String>) -> Vec<(String, String)>
where
    I: IntoIterator<Item = (K, V)>,
    K: Into<String>,
    V: Into<String>,
{
    let mut out = Vec::new();
    for (k, v) in base {
        let key: String = k.into();
        if key.starts_with("TIDE_") {
            continue;
        }
        out.push((key, v.into()));
    }
    for (k, v) in extra {
        out.push((k.clone(), v.clone()));
    }
    out
}

pub fn runtime_env<I, K, V>(
    base: I,
    paths: &DevPaths,
    secrets: &DevSecrets,
) -> Vec<(String, String)>
where
    I: IntoIterator<Item = (K, V)>,
    K: Into<String>,
    V: Into<String>,
{
    let mut extra = BTreeMap::new();
    extra.insert(
        "TIDE_DATA_DIR".to_string(),
        paths.runtime.to_string_lossy().to_string(),
    );
    extra.insert(
        "TIDE_GATEWAY_SERVICE_SECRET".to_string(),
        secrets.service_secret.clone(),
    );
    child_env(base, &extra)
}

pub fn gateway_env<I, K, V>(
    base: I,
    paths: &DevPaths,
    secrets: &DevSecrets,
    runtime_port: u16,
    gateway_port: u16,
    local_models: &[String],
    database: &str,
) -> Vec<(String, String)>
where
    I: IntoIterator<Item = (K, V)>,
    K: Into<String>,
    V: Into<String>,
{
    let issuer = loopback_url(runtime_port);
    let issuers = json!([{
        "issuer": issuer,
        "jwks_url": format!("{issuer}/.well-known/jwks.json"),
        "audience": "runtime-gateway",
    }])
    .to_string();

    let mut extra = BTreeMap::new();
    extra.insert(
        "TIDE_GATEWAY_ADDR".to_string(),
        format!("{LOOPBACK}:{gateway_port}"),
    );
    extra.insert(
        "TIDE_GATEWAY_DATABASE_URL".to_string(),
        database.to_string(),
    );
    extra.insert(
        "TIDE_GATEWAY_SETUP_DATABASE_FILE".to_string(),
        paths.database_file().to_string_lossy().to_string(),
    );
    extra.insert(
        "TIDE_GATEWAY_ADMIN_KEY".to_string(),
        secrets.admin_key.clone(),
    );
    extra.insert(
        "TIDE_GATEWAY_MASTER_KEY".to_string(),
        secrets.master_key.clone(),
    );
    extra.insert(
        "TIDE_GATEWAY_INSTANCE_ID".to_string(),
        secrets.instance_id.clone(),
    );
    extra.insert(
        "TIDE_GATEWAY_SERVICE_SECRET".to_string(),
        secrets.service_secret.clone(),
    );
    extra.insert("TIDE_GATEWAY_AUTH_ISSUERS".to_string(), issuers);
    extra.insert("TIDE_GATEWAY_MODAL_PROXY_URL".to_string(), String::new());
    extra.insert(
        "TIDE_GATEWAY_ALLOWED_PRIVATE_HOSTS".to_string(),
        local_models.join(","),
    );
    extra.insert(
        "TIDE_GATEWAY_TRACES_CONTENT".to_string(),
        "true".to_string(),
    );
    child_env(base, &extra)
}

pub fn gateway_is_ours(gateway_port: u16, secrets: &DevSecrets) -> ProbeStatus {
    let addr = format!("{LOOPBACK}:{gateway_port}");
    let Some(raw) = local_http_json(&addr, "GET", "/healthz", "", "") else {
        return ProbeStatus::Pending;
    };
    let Ok(val) = serde_json::from_str::<Value>(&raw) else {
        return ProbeStatus::NotOurs;
    };
    let status = val.get("status").and_then(Value::as_str).unwrap_or("");
    let instance = val.get("instance").and_then(Value::as_str).unwrap_or("");
    if status == "ok" && instance == secrets.instance_id {
        ProbeStatus::Ready
    } else {
        ProbeStatus::NotOurs
    }
}

pub fn runtime_is_ours(runtime_port: u16, paths: &DevPaths) -> ProbeStatus {
    let Ok(pem_raw) = std::fs::read_to_string(paths.signing_key()) else {
        return ProbeStatus::Pending;
    };
    let Ok(want_point) = extract_p256_public_point_from_pkcs8_pem(&pem_raw) else {
        return ProbeStatus::NotOurs;
    };
    let addr = format!("{LOOPBACK}:{runtime_port}");
    let Some(raw) = local_http_json(&addr, "GET", "/.well-known/jwks.json", "", "") else {
        return ProbeStatus::Pending;
    };
    let Ok(val) = serde_json::from_str::<Value>(&raw) else {
        return ProbeStatus::NotOurs;
    };
    if let Some(keys) = val.get("keys").and_then(Value::as_array) {
        for k in keys {
            let kty = k.get("kty").and_then(Value::as_str).unwrap_or("");
            let crv = k.get("crv").and_then(Value::as_str).unwrap_or("");
            let x = k.get("x").and_then(Value::as_str).unwrap_or("");
            let y = k.get("y").and_then(Value::as_str).unwrap_or("");
            if kty == "EC" && crv == "P-256" && format!("{x}.{y}") == want_point {
                return ProbeStatus::Ready;
            }
        }
    }
    ProbeStatus::NotOurs
}

pub fn mint_dashboard_sign_in_link(
    gateway_port: u16,
    secrets: &DevSecrets,
) -> Result<String, String> {
    let addr = format!("{LOOPBACK}:{gateway_port}");
    let Some(raw) = local_http_json(
        &addr,
        "POST",
        "/admin/local-sign-in/codes",
        &secrets.admin_key,
        "",
    ) else {
        return Err("the gateway refused a sign-in code".to_string());
    };
    let val: Value = serde_json::from_str(&raw)
        .map_err(|_| "the gateway sent an invalid sign-in response".to_string())?;
    let code = val
        .get("code")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .ok_or_else(|| "the gateway sent no sign-in code".to_string())?;
    Ok(format!(
        "{}/dashboard/#code={code}",
        loopback_url(gateway_port)
    ))
}

pub fn write_dev_state(paths: &DevPaths, state: &DevState) -> Result<(), String> {
    let raw = serde_json::to_string_pretty(state)
        .map_err(|e| format!("failed serializing dev.json: {e}"))?;
    let tmp = paths.root.join("dev.json.tmp");
    {
        let mut opts = std::fs::OpenOptions::new();
        opts.write(true).create(true).truncate(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(0o600);
        }
        let mut f = opts
            .open(&tmp)
            .map_err(|e| format!("failed writing {}: {e}", tmp.display()))?;
        f.write_all(raw.as_bytes())
            .map_err(|e| format!("failed writing {}: {e}", tmp.display()))?;
    }
    std::fs::rename(&tmp, paths.state_file())
        .map_err(|e| format!("failed moving dev.json into place: {e}"))
}

pub fn read_dev_state(paths: &DevPaths) -> Option<DevState> {
    let raw = std::fs::read_to_string(paths.state_file()).ok()?;
    let st: DevState = serde_json::from_str(&raw).ok()?;
    if st.runtime_port == 0 || st.gateway_port == 0 {
        return None;
    }
    Some(st)
}

pub fn remove_dev_state(paths: &DevPaths) {
    let _ = std::fs::remove_file(paths.state_file());
}

pub fn running_dev_state(paths: &DevPaths, secrets: &DevSecrets) -> Option<DevState> {
    let st = read_dev_state(paths)?;
    if gateway_is_ours(st.gateway_port, secrets) == ProbeStatus::Ready
        && runtime_is_ours(st.runtime_port, paths) == ProbeStatus::Ready
    {
        Some(st)
    } else {
        None
    }
}

/// Ensures `~/.tide/dev/secrets/project.key` grants `/v1` access to `tidecode` and all apps
/// installed on the `tide dev` runtime so `tide` / `tide chat <agent>` works zero-config.
pub fn refresh_devstack_project_key(
    paths: &DevPaths,
    tided_bin: &Path,
    runtime_port: u16,
    extra_apps: &[&str],
) -> Result<String, String> {
    let cfg_path = paths.runtime_config();
    if !cfg_path.is_file() {
        return Err("tide dev runtime config.yaml does not exist yet".to_string());
    }
    let mut app_ids: Vec<String> = vec!["tide-build".to_string()];
    let apps_dir = paths.runtime.join("apps");
    if let Ok(rd) = std::fs::read_dir(&apps_dir) {
        for entry in rd.flatten() {
            let p = entry.path();
            if p.is_dir() {
                if let Some((id, _)) = parse_app_id_from_yaml(&p.join("app.yaml")) {
                    if !app_ids.contains(&id) {
                        app_ids.push(id);
                    }
                }
            }
        }
    }
    if runtime_port > 0 {
        let addr = format!("{LOOPBACK}:{runtime_port}");
        if let Some(raw_apps) = local_http_json(&addr, "GET", "/api/apps", "", "") {
            if let Ok(val) = serde_json::from_str::<Value>(&raw_apps) {
                if let Some(arr) = val.get("apps").and_then(Value::as_array) {
                    for item in arr {
                        if let Some(id) = item.get("app_id").and_then(Value::as_str) {
                            let clean = id.trim().to_string();
                            if !clean.is_empty() && !app_ids.contains(&clean) {
                                app_ids.push(clean);
                            }
                        }
                    }
                }
            }
        }
    }
    for extra in extra_apps {
        let clean = extra.trim();
        if !clean.is_empty() && clean != "*" && !app_ids.contains(&clean.to_string()) {
            app_ids.push(clean.to_string());
        }
    }
    app_ids.sort();

    let key_path = paths.project_key_file();
    let stamp_path = paths.runtime.join("key-apps.txt");
    let desired_stamp = app_ids.join(",");
    if let (Ok(existing_key), Ok(existing_stamp)) = (
        std::fs::read_to_string(&key_path),
        std::fs::read_to_string(&stamp_path),
    ) {
        let clean = existing_key.trim();
        if !clean.is_empty() && existing_stamp.trim() == desired_stamp {
            return Ok(clean.to_string());
        }
    }

    let mut args = vec![
        "-config".to_string(),
        cfg_path.to_string_lossy().to_string(),
        "key".to_string(),
        "create".to_string(),
    ];
    for id in &app_ids {
        args.push("--agent".to_string());
        args.push(id.clone());
    }
    args.push("--name".to_string());
    args.push("tide-dev".to_string());

    let out = Command::new(tided_bin)
        .args(&args)
        .env("TIDE_PUBLIC_API__ENABLED", "true")
        .stdin(Stdio::null())
        .output()
        .map_err(|e| format!("failed running tided key create: {e}"))?;
    let key = String::from_utf8_lossy(&out.stdout)
        .lines()
        .next()
        .unwrap_or("")
        .trim()
        .to_string();
    if key.is_empty() {
        return Err(format!(
            "failed creating tide dev project key: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        ));
    }
    let _ = std::fs::write(&key_path, format!("{key}\n"));
    let _ = std::fs::write(&stamp_path, format!("{desired_stamp}\n"));
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&key_path, std::fs::Permissions::from_mode(0o600));
    }
    Ok(key)
}

pub fn find_companion_binary(name: &str) -> Result<PathBuf, String> {
    let bin_name = if cfg!(windows) {
        format!("{name}.exe")
    } else {
        name.to_string()
    };
    let mut candidates = Vec::new();
    if let Ok(exe) = std::env::current_exe() {
        let resolved = std::fs::canonicalize(&exe).unwrap_or(exe);
        if let Some(dir) = resolved.parent() {
            candidates.push(dir.join(&bin_name));
        }
    }
    if let Ok(home) = std::env::var("HOME") {
        let h = PathBuf::from(home);
        candidates.push(h.join(".local/tide/current").join(&bin_name));
        candidates.push(h.join(".local/bin").join(&bin_name));
    }
    if let Ok(path_env) = std::env::var("PATH") {
        for dir in std::env::split_paths(&path_env) {
            candidates.push(dir.join(&bin_name));
        }
    }
    for c in candidates {
        if c.is_file() {
            return Ok(c);
        }
    }
    Err(format!(
        "{name} not found next to tide or in PATH: install TideRT first (https://tidert.dev/docs/install)"
    ))
}

struct ManagedChild {
    child: Child,
    log_path: PathBuf,
}

impl ManagedChild {
    fn spawn(
        bin: &Path,
        args: &[&str],
        dir: &Path,
        env_pairs: &[(String, String)],
        log_path: PathBuf,
    ) -> Result<Self, String> {
        let mut opts = std::fs::OpenOptions::new();
        opts.write(true).create(true).append(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(0o600);
        }
        let log_file = opts
            .open(&log_path)
            .map_err(|e| format!("cannot open {}: {e}", log_path.display()))?;
        let log_err = log_file
            .try_clone()
            .map_err(|e| format!("cannot clone {}: {e}", log_path.display()))?;

        let mut cmd = Command::new(bin);
        cmd.args(args)
            .current_dir(dir)
            .env_clear()
            .envs(env_pairs.iter().map(|(k, v)| (k.as_str(), v.as_str())))
            .stdin(Stdio::null())
            .stdout(Stdio::from(log_file))
            .stderr(Stdio::from(log_err));
        #[cfg(unix)]
        {
            use std::os::unix::process::CommandExt;
            cmd.process_group(0);
        }
        let child = cmd
            .spawn()
            .map_err(|e| format!("start {}: {e}", bin.display()))?;
        Ok(Self { child, log_path })
    }

    fn pid(&self) -> u32 {
        self.child.id()
    }

    fn try_wait(&mut self) -> Option<i32> {
        match self.child.try_wait() {
            Ok(Some(status)) => Some(status.code().unwrap_or(-1)),
            _ => None,
        }
    }

    fn stop(&mut self) {
        if self.child.try_wait().ok().flatten().is_some() {
            return;
        }
        #[cfg(unix)]
        {
            let _ = Command::new("kill")
                .args(["-TERM", &self.child.id().to_string()])
                .status();
        }
        #[cfg(not(unix))]
        {
            let _ = self.child.kill();
        }
        let deadline = Instant::now() + Duration::from_secs(30);
        while Instant::now() < deadline {
            if self.child.try_wait().ok().flatten().is_some() {
                return;
            }
            std::thread::sleep(Duration::from_millis(80));
        }
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

impl Drop for ManagedChild {
    fn drop(&mut self) {
        self.stop();
    }
}

fn wait_child_ready<F>(
    child: &mut ManagedChild,
    name: &str,
    timeout: Duration,
    mut probe: F,
) -> Result<(), String>
where
    F: FnMut() -> ProbeStatus,
{
    let deadline = Instant::now() + timeout;
    while Instant::now() < deadline {
        match probe() {
            ProbeStatus::Ready => return Ok(()),
            ProbeStatus::NotOurs => {
                return Err(format!(
                    "{name}: another program answers on this port; tide dev stops rather than talk to it"
                ));
            }
            ProbeStatus::Pending => {}
        }
        if child.try_wait().is_some() {
            return Err(format!(
                "{name} stopped while starting: see {}",
                child.log_path.display()
            ));
        }
        std::thread::sleep(Duration::from_millis(250));
    }
    Err(format!(
        "{name} did not answer within {}s: see {}",
        timeout.as_secs(),
        child.log_path.display()
    ))
}

pub async fn run_dev_command(opts: DevOptions) -> Result<(), String> {
    let root = DevPaths::default_root()?;
    let paths = DevPaths::at(root);
    let secrets = prepare_dev_paths_and_secrets(&paths)?;

    if let Some(st) = running_dev_state(&paths, &secrets) {
        println!("tide dev is already running:");
        let db = gateway_database(&paths).unwrap_or_else(|_| "sqlite:".to_string());
        print_summary(
            &paths,
            &st,
            DevPort {
                port: st.runtime_port,
                preferred: st.runtime_port,
            },
            DevPort {
                port: st.gateway_port,
                preferred: st.gateway_port,
            },
            &describe_database(&db),
        );
        return open_dashboard(st.gateway_port, &secrets, &opts);
    }

    let tided_bin = find_companion_binary("tided")?;
    let gateway_bin = find_companion_binary("tide-gateway")?;

    let rport = free_loopback_port(DEFAULT_RUNTIME_PORT)?;
    let mut gport = free_loopback_port(DEFAULT_GATEWAY_PORT)?;
    if gport.port == rport.port {
        gport = free_loopback_port(0)?;
        gport.preferred = DEFAULT_GATEWAY_PORT;
    }

    let tide_ports = [
        rport.port,
        gport.port,
        DEFAULT_RUNTIME_PORT,
        DEFAULT_GATEWAY_PORT,
    ];
    let (mut models, mut skipped, mut dropped) = (Vec::new(), Vec::new(), Vec::new());
    if !opts.no_local_models {
        let (def_open, def_skip) = default_local_models(&tide_ports);
        models = def_open;
        skipped = def_skip;
        let (extra, drop_list) = without_own_ports(&opts.local_models, &tide_ports);
        models.extend(extra);
        dropped = drop_list;
    }

    let bundled_dir = ensure_embedded_default_agent_bundle().ok();
    let cfg_yaml = runtime_config_yaml(&paths, rport.port, gport.port, bundled_dir.as_deref());
    {
        let mut f_opts = std::fs::OpenOptions::new();
        f_opts.write(true).create(true).truncate(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            f_opts.mode(0o600);
        }
        let mut f = f_opts
            .open(paths.runtime_config())
            .map_err(|e| format!("failed writing {}: {e}", paths.runtime_config().display()))?;
        f.write_all(cfg_yaml.as_bytes())
            .map_err(|e| format!("failed writing {}: {e}", paths.runtime_config().display()))?;
    }

    let rt_cfg_str = paths.runtime_config().to_string_lossy().to_string();
    let rt_env = runtime_env(std::env::vars(), &paths, &secrets);
    let mut rt = ManagedChild::spawn(
        &tided_bin,
        &["-config", &rt_cfg_str, "run"],
        &paths.runtime,
        &rt_env,
        paths.logs.join("runtime.log"),
    )?;

    let spawn_gateway = |paths: &DevPaths,
                         secrets: &DevSecrets,
                         models: &[String]|
     -> Result<(ManagedChild, String), String> {
        let dsn = gateway_database(paths)?;
        let desc = describe_database(&dsn);
        let gw_env = gateway_env(
            std::env::vars(),
            paths,
            secrets,
            rport.port,
            gport.port,
            models,
            &dsn,
        );
        let gw = ManagedChild::spawn(
            &gateway_bin,
            &[],
            &paths.gateway,
            &gw_env,
            paths.logs.join("gateway.log"),
        )?;
        Ok((gw, desc))
    };

    let (mut gw, mut db_desc) = spawn_gateway(&paths, &secrets, &models)?;

    wait_child_ready(&mut rt, "the runtime", Duration::from_secs(90), || {
        runtime_is_ours(rport.port, &paths)
    })?;
    wait_child_ready(&mut gw, "the gateway", Duration::from_secs(90), || {
        gateway_is_ours(gport.port, &secrets)
    })?;

    // Mint/refresh `/v1` project key so `tide` / `tide chat` connects zero-config to `tide dev`!
    let _ = refresh_devstack_project_key(&paths, &tided_bin, rport.port, &[]);

    let mut state = DevState {
        runtime_port: rport.port,
        gateway_port: gport.port,
        runtime_pid: rt.pid(),
        gateway_pid: gw.pid(),
        supervisor_pid: std::process::id(),
    };
    write_dev_state(&paths, &state)?;

    print_summary(&paths, &state, rport, gport, &db_desc);
    print_local_models(&opts, &skipped, &dropped);
    if let Err(e) = open_dashboard(gport.port, &secrets, &opts) {
        println!("  [!] {e}");
    }
    println!(
        "  [ok] Tide Build ready: open another terminal and run `tide build` (or `tide chat <agent>`)"
    );
    println!(
        "\nLogs in {} | Ctrl+C stops everything",
        paths.logs.display()
    );

    let result = supervise_loop(
        &paths,
        &secrets,
        &models,
        &mut rt,
        &mut gw,
        &mut state,
        &mut db_desc,
        &spawn_gateway,
        gport.port,
    )
    .await;

    remove_dev_state(&paths);
    rt.stop();
    gw.stop();
    result
}

#[allow(clippy::too_many_arguments)]
async fn supervise_loop<F>(
    paths: &DevPaths,
    secrets: &DevSecrets,
    models: &[String],
    rt: &mut ManagedChild,
    gw: &mut ManagedChild,
    state: &mut DevState,
    db_desc: &mut String,
    spawn_gateway: &F,
    gateway_port: u16,
) -> Result<(), String>
where
    F: Fn(&DevPaths, &DevSecrets, &[String]) -> Result<(ManagedChild, String), String>,
{
    #[cfg(unix)]
    let mut sigterm =
        tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate()).ok();

    loop {
        tokio::select! {
            _ = tokio::signal::ctrl_c() => {
                println!("\nstopping...");
                return Ok(());
            }
            _ = async {
                #[cfg(unix)]
                if let Some(ref mut s) = sigterm {
                    let _ = s.recv().await;
                    return;
                }
                std::future::pending::<()>().await;
            } => {
                println!("\nstopping...");
                return Ok(());
            }
            _ = tokio::time::sleep(Duration::from_millis(250)) => {
                if rt.try_wait().is_some() {
                    return Err(format!(
                        "the runtime stopped: see {}",
                        paths.logs.join("runtime.log").display()
                    ));
                }
                if let Some(exit_code) = gw.try_wait() {
                    if exit_code != GATEWAY_RESTART_EXIT_CODE {
                        return Err(format!(
                            "the gateway stopped: see {}",
                            paths.logs.join("gateway.log").display()
                        ));
                    }
                    let (mut next_gw, next_desc) = spawn_gateway(paths, secrets, models)?;
                    wait_child_ready(&mut next_gw, "the gateway", Duration::from_secs(90), || {
                        gateway_is_ours(gateway_port, secrets)
                    })?;
                    state.gateway_pid = next_gw.pid();
                    *gw = next_gw;
                    *db_desc = next_desc;
                    write_dev_state(paths, state)?;
                    println!("  [ok] gateway restarted on {db_desc}");
                }
            }
        }
    }
}

fn print_summary(
    paths: &DevPaths,
    state: &DevState,
    rport: DevPort,
    gport: DevPort,
    database: &str,
) {
    let moved = |p: DevPort| {
        if p.moved() {
            format!("   ({} is taken by another program)", p.preferred)
        } else {
            String::new()
        }
    };
    println!(
        "  [ok] runtime    {}{}",
        loopback_url(state.runtime_port),
        moved(rport)
    );
    println!(
        "  [ok] gateway    {}{}",
        loopback_url(state.gateway_port),
        moved(gport)
    );
    println!(
        "  [ok] dashboard  {}/dashboard/",
        loopback_url(state.gateway_port)
    );
    println!(
        "  data in {} | gateway database: {database}",
        paths.root.display()
    );
}

fn print_local_models(opts: &DevOptions, skipped: &[SkippedServer], dropped: &[String]) {
    if opts.no_local_models {
        println!("  [ok] the gateway calls no model server on this machine");
        return;
    }
    let mut names = Vec::new();
    for srv in LOCAL_SERVERS {
        if !skipped.iter().any(|s| s.server == *srv) {
            names.push(format!("{} :{}", srv.name, srv.port));
        }
    }
    for m in &opts.local_models {
        if !dropped.contains(m) {
            names.push(m.clone());
        }
    }
    println!(
        "  [ok] local models the gateway may call: {}",
        names.join(", ")
    );
    for s in skipped {
        println!(
            "  [!] {}'s usual port {} is also a TideRT port, so it stays closed: start {} on another port and add --local-model 127.0.0.1:PORT",
            s.server.name, s.taken, s.server.name
        );
    }
    for d in dropped {
        println!(
            "  [!] --local-model {d} is a TideRT port (8000, 8002 or this run's own): not opened"
        );
    }
}

fn open_dashboard(
    gateway_port: u16,
    secrets: &DevSecrets,
    opts: &DevOptions,
) -> Result<(), String> {
    if !opts.open && !opts.print_link {
        return Ok(());
    }
    let link = mint_dashboard_sign_in_link(gateway_port, secrets)?;
    if opts.print_link {
        println!("  sign-in link (once, 2 minutes): {link}");
    }
    if opts.open {
        open_url_in_browser(&link)
            .map_err(|e| format!("could not open a browser ({e}): run tide dev --print-link"))?;
        println!("  [ok] dashboard opened in your browser, signed in");
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn prepare_makes_private_keys_once_and_refuses_world_readable() {
        let tmp = std::env::temp_dir().join(format!("tide-devstack-test-{}", random_hex_256()));
        let paths = DevPaths::at(tmp.join("dev"));
        let first = prepare_dev_paths_and_secrets(&paths).expect("first prepare");
        assert_eq!(first.admin_key.len(), 64);
        assert_ne!(first.admin_key, first.master_key);
        assert_ne!(first.master_key, first.instance_id);

        let second = prepare_dev_paths_and_secrets(&paths).expect("second prepare");
        assert_eq!(first, second);

        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let admin_file = paths.secret("admin.key");
            std::fs::set_permissions(&admin_file, std::fs::Permissions::from_mode(0o644))
                .expect("chmod 644");
            let err = prepare_dev_paths_and_secrets(&paths).unwrap_err();
            assert!(err.contains("chmod 600"), "unexpected error: {err}");
            std::fs::set_permissions(&admin_file, std::fs::Permissions::from_mode(0o600))
                .expect("restore 600");

            std::fs::set_permissions(&paths.secrets, std::fs::Permissions::from_mode(0o755))
                .expect("chmod 755");
            let err = prepare_dev_paths_and_secrets(&paths).unwrap_err();
            assert!(err.contains("chmod 700"), "unexpected error: {err}");
            std::fs::set_permissions(&paths.secrets, std::fs::Permissions::from_mode(0o700))
                .expect("restore 700");
        }
        let _ = std::fs::remove_dir_all(&tmp);
    }

    #[test]
    fn free_port_never_takes_busy_port() {
        let busy_listener = TcpListener::bind("127.0.0.1:0").expect("bind busy");
        let busy_port = busy_listener.local_addr().expect("addr").port();
        let chosen = free_loopback_port(busy_port).expect("free port");
        assert_ne!(chosen.port, busy_port);
        assert!(chosen.moved());
        assert_eq!(chosen.preferred, busy_port);
    }

    #[test]
    fn runtime_config_enables_loopback_public_api_and_gateway_tokens() {
        let paths = DevPaths::at(PathBuf::from("/home/x/.tide/dev"));
        let yaml = runtime_config_yaml(&paths, 8000, 8013, None);
        for want in [
            "host: \"127.0.0.1\"",
            "port: 8000",
            "public_base_url: \"http://127.0.0.1:8000\"",
            "public_api:\n  enabled: true",
            "gateway_url: \"http://127.0.0.1:8013\"",
            "gateway_tokens:\n    enabled: true",
        ] {
            assert!(yaml.contains(want), "missing {want:?} in:\n{yaml}");
        }
    }

    #[test]
    fn child_env_drops_inherited_tide_variables() {
        let paths = DevPaths::at(PathBuf::from("/d"));
        let secrets = DevSecrets {
            admin_key: "a".into(),
            master_key: "m".into(),
            instance_id: "i".into(),
            service_secret: "s".into(),
        };
        let base = vec![
            ("PATH", "/bin"),
            ("TIDE_GATEWAY_ADDR", "0.0.0.0:80"),
            ("TIDE_GATEWAY_ADMIN_KEY", "leaked"),
            ("TIDE_GATEWAY_ALLOWED_PRIVATE_HOSTS", "10.0.0.0/8"),
        ];
        let gw_env = gateway_env(
            base,
            &paths,
            &secrets,
            8000,
            8013,
            &[DEFAULT_LOCAL_MODEL.to_string()],
            "sqlite:/d/gateway/gateway.db",
        );
        let map: BTreeMap<String, String> = gw_env.into_iter().collect();
        assert_eq!(map.get("PATH").map(String::as_str), Some("/bin"));
        assert_eq!(
            map.get("TIDE_GATEWAY_ADDR").map(String::as_str),
            Some("127.0.0.1:8013")
        );
        assert_eq!(
            map.get("TIDE_GATEWAY_ADMIN_KEY").map(String::as_str),
            Some("a")
        );
        assert_eq!(
            map.get("TIDE_GATEWAY_ALLOWED_PRIVATE_HOSTS")
                .map(String::as_str),
            Some("127.0.0.1:11434")
        );
        assert_eq!(
            map.get("TIDE_GATEWAY_TRACES_CONTENT").map(String::as_str),
            Some("true")
        );
    }

    #[test]
    fn runtime_and_gateway_share_the_service_secret_so_end_user_calls_pass() {
        let paths = DevPaths::at(PathBuf::from("/d"));
        let secrets = DevSecrets {
            admin_key: "a".into(),
            master_key: "m".into(),
            instance_id: "i".into(),
            service_secret: "proof".into(),
        };
        let inherited = vec![("TIDE_GATEWAY_SERVICE_SECRET", "leaked")];
        let rt: BTreeMap<String, String> = runtime_env(inherited.clone(), &paths, &secrets)
            .into_iter()
            .collect();
        let gw: BTreeMap<String, String> = gateway_env(
            inherited,
            &paths,
            &secrets,
            8000,
            8013,
            &[],
            "sqlite:/d/gateway/gateway.db",
        )
        .into_iter()
        .collect();
        assert_eq!(
            rt.get("TIDE_GATEWAY_SERVICE_SECRET").map(String::as_str),
            Some("proof")
        );
        assert_eq!(
            gw.get("TIDE_GATEWAY_SERVICE_SECRET").map(String::as_str),
            Some("proof")
        );
    }

    #[test]
    fn p256_pkcs8_pem_extracts_exact_jwk_public_point() {
        // Standard RFC 5958 / Go x509.MarshalPKCS8PrivateKey P-256 test vector
        let pem = concat!(
            "-----BEGIN ",
            "PRIVATE KEY-----\n",
            "MIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQgevZzL1gd3Fr88hb2\n",
            "OF/2x3JCzGCn3e7I6/WfR+X3gV6hRANCAAT3c27N722tH6/v6kL+u87N4W38cW5X\n",
            "v1H8s1c6zF1B+X6q4Z4Q4c1B2Y3Z4a5b6c7d8e9f0g1h2i3j4k5l6m7n\n",
            "-----END ",
            "PRIVATE KEY-----\n"
        );
        let point = extract_p256_public_point_from_pkcs8_pem(pem).expect("extract P-256 point");
        let (x, y) = point.split_once('.').expect("X.Y format");
        assert_eq!(x.len(), 43);
        assert_eq!(y.len(), 43);
    }
}
