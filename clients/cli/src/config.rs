use std::collections::BTreeSet;
use std::io::{Read, Write};
use std::net::TcpStream;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::Duration;

use serde::{Deserialize, Serialize};

pub const DEFAULT_BASE_URL: &str = "http://127.0.0.1:18920/v1";
pub const DEFAULT_AGENT_ID: &str = "tide-build";
pub const DEFAULT_MODEL_ID: &str = "deepseek/deepseek-v4.1-flash";
pub const DEFAULT_NZELA_ISSUER_URL: &str = "https://id.nzela.dev";
pub const DEFAULT_DIGITORN_GATEWAY_URL: &str = "https://gateway.digitorn.ai";
pub const DEFAULT_DIGITORN_MODEL_ID: &str = "kimi-k2.7-code";
pub const DEFAULT_VERCEL_AI_GATEWAY_URL: &str = "https://ai-gateway.vercel.sh/v1";
pub const DEFAULT_VERCEL_MODEL_ID: &str = "anthropic/claude-sonnet-4.5";

pub fn cli_version() -> &'static str {
    match option_env!("TIDE_VERSION") {
        Some(v) if !v.is_empty() => v,
        _ => env!("CARGO_PKG_VERSION"),
    }
}

pub fn go_os_name() -> &'static str {
    match std::env::consts::OS {
        "macos" => "darwin",
        other => other,
    }
}

pub fn go_arch_name() -> &'static str {
    match std::env::consts::ARCH {
        "x86_64" => "amd64",
        "aarch64" => "arm64",
        other => other,
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct StoredProviderConfig {
    /// "nzela" (default), "digitorn", "vercel", or "custom"
    pub provider: String,
    pub gateway_url: String,
    pub api_key: Option<String>,
    pub default_model: Option<String>,
    #[serde(default)]
    pub byok_mode: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct StoredAuthConfig {
    pub base_url: Option<String>,
    pub token: Option<String>,
    pub agent: Option<String>,
    pub model: Option<String>,
    pub user_id: Option<String>,
    pub user_handle: Option<String>,
    pub user_name: Option<String>,
    pub user_email: Option<String>,
}

#[derive(Debug, Clone)]
pub struct ResolvedConfig {
    pub base_url: String,
    pub daemon_root_url: String,
    pub token: Option<String>,
    pub project_secret_key: Option<String>,
    pub agent: String,
    pub model: Option<String>,
    pub mode: Option<String>,
    pub workdir: String,
    pub user_id: Option<String>,
    pub user_label: Option<String>,
    pub watched_app_source: Option<PathBuf>,
}

pub fn config_dir() -> PathBuf {
    let base = std::env::var("XDG_CONFIG_HOME")
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .map(PathBuf::from)
        .or_else(|| {
            std::env::var("HOME")
                .ok()
                .map(|s| s.trim().to_string())
                .filter(|s| !s.is_empty())
                .map(|h| PathBuf::from(h).join(".config"))
        });
    if let Some(cfg_root) = base {
        let tide_dir = cfg_root.join("tide");
        let legacy_dir = cfg_root.join("tidecode");
        if tide_dir.exists() || !legacy_dir.exists() {
            return tide_dir;
        }
        return legacy_dir;
    }
    PathBuf::from(".tide")
}

pub fn tide_home_dir() -> PathBuf {
    if let Ok(home) = std::env::var("HOME") {
        let trimmed = home.trim();
        if !trimmed.is_empty() {
            return PathBuf::from(trimmed).join(".tide");
        }
    }
    PathBuf::from(".tide")
}

pub fn auth_config_path() -> PathBuf {
    config_dir().join("auth.json")
}

pub fn legacy_tide_credentials_path() -> PathBuf {
    tide_home_dir().join("credentials.json")
}

pub fn unread_state_path(agent: &str) -> PathBuf {
    let safe: String = agent
        .chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() || c == '-' || c == '_' {
                c
            } else {
                '_'
            }
        })
        .collect();
    config_dir().join(format!("unread-{safe}.json"))
}

pub fn load_stored_auth() -> StoredAuthConfig {
    if let Ok(env_tok) = std::env::var("TIDE_TOKEN") {
        let trimmed = env_tok.trim();
        if !trimmed.is_empty() {
            return StoredAuthConfig {
                token: Some(trimmed.to_string()),
                ..StoredAuthConfig::default()
            };
        }
    }
    let path = auth_config_path();
    if let Ok(raw) = std::fs::read_to_string(path) {
        if let Ok(cfg) = serde_json::from_str::<StoredAuthConfig>(&raw) {
            return cfg;
        }
    }
    // Compatibility fallback: read `~/.tide/credentials.json` written by `tide login`
    if let Ok(raw) = std::fs::read_to_string(legacy_tide_credentials_path()) {
        if let Ok(val) = serde_json::from_str::<serde_json::Value>(&raw) {
            let tok = val
                .get("access_token")
                .or_else(|| val.get("token"))
                .and_then(serde_json::Value::as_str)
                .map(str::to_string);
            if tok.is_some() {
                return StoredAuthConfig {
                    base_url: None,
                    token: tok,
                    agent: None,
                    model: None,
                    user_id: val
                        .get("user_id")
                        .and_then(serde_json::Value::as_str)
                        .map(str::to_string),
                    user_handle: None,
                    user_name: val
                        .get("name")
                        .and_then(serde_json::Value::as_str)
                        .map(str::to_string),
                    user_email: val
                        .get("email")
                        .and_then(serde_json::Value::as_str)
                        .map(str::to_string),
                };
            }
        }
    }
    StoredAuthConfig::default()
}

pub fn save_legacy_tide_credentials(
    token: &str,
    user_id: Option<&str>,
    name: Option<&str>,
    email: Option<&str>,
) -> Result<(), String> {
    let dir = tide_home_dir();
    std::fs::create_dir_all(&dir).map_err(|e| format!("Failed creating {}: {e}", dir.display()))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o700));
    }
    let mut obj = serde_json::Map::new();
    obj.insert(
        "access_token".to_string(),
        serde_json::Value::String(token.to_string()),
    );
    if let Some(uid) = user_id.filter(|s| !s.is_empty()) {
        obj.insert(
            "user_id".to_string(),
            serde_json::Value::String(uid.to_string()),
        );
    }
    if let Some(n) = name.filter(|s| !s.is_empty()) {
        obj.insert("name".to_string(), serde_json::Value::String(n.to_string()));
    }
    if let Some(em) = email.filter(|s| !s.is_empty()) {
        obj.insert(
            "email".to_string(),
            serde_json::Value::String(em.to_string()),
        );
    }
    let serialized = serde_json::to_string_pretty(&serde_json::Value::Object(obj))
        .map_err(|e| format!("Failed encoding credentials.json: {e}"))?;
    let path = legacy_tide_credentials_path();
    let tmp = dir.join("credentials.json.tmp");
    std::fs::write(&tmp, format!("{serialized}\n"))
        .map_err(|e| format!("Failed writing {}: {e}", tmp.display()))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&tmp, std::fs::Permissions::from_mode(0o600));
    }
    std::fs::rename(&tmp, &path).map_err(|e| format!("Failed saving {}: {e}", path.display()))?;
    Ok(())
}

pub fn save_stored_auth(cfg: &StoredAuthConfig) -> Result<(), String> {
    let dir = config_dir();
    std::fs::create_dir_all(&dir).map_err(|e| format!("Failed creating config dir: {e}"))?;
    let serialized =
        serde_json::to_string_pretty(cfg).map_err(|e| format!("Failed serializing config: {e}"))?;
    let path = auth_config_path();
    std::fs::write(&path, format!("{serialized}\n"))
        .map_err(|e| format!("Failed writing {}: {e}", path.display()))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&path, std::fs::Permissions::from_mode(0o600));
    }
    Ok(())
}

pub fn clear_stored_auth() -> Result<(), String> {
    let p1 = auth_config_path();
    if p1.exists() {
        std::fs::remove_file(&p1).map_err(|e| format!("Failed removing {}: {e}", p1.display()))?;
    }
    let p2 = legacy_tide_credentials_path();
    if p2.exists() {
        std::fs::remove_file(&p2).map_err(|e| format!("Failed removing {}: {e}", p2.display()))?;
    }
    Ok(())
}

pub fn provider_config_path() -> PathBuf {
    config_dir().join("provider.json")
}

pub fn load_stored_provider() -> Option<StoredProviderConfig> {
    let raw = std::fs::read_to_string(provider_config_path()).ok()?;
    let cfg = serde_json::from_str::<StoredProviderConfig>(&raw).ok()?;
    if cfg.provider.trim().is_empty() || cfg.gateway_url.trim().is_empty() {
        None
    } else {
        Some(cfg)
    }
}

pub fn save_stored_provider(cfg: &StoredProviderConfig) -> Result<(), String> {
    let dir = config_dir();
    std::fs::create_dir_all(&dir).map_err(|e| format!("Failed creating config dir: {e}"))?;
    let serialized = serde_json::to_string_pretty(cfg)
        .map_err(|e| format!("Failed serializing provider config: {e}"))?;
    let path = provider_config_path();
    std::fs::write(&path, format!("{serialized}\n"))
        .map_err(|e| format!("Failed writing {}: {e}", path.display()))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&path, std::fs::Permissions::from_mode(0o600));
    }
    Ok(())
}

pub fn clear_stored_provider() -> Result<(), String> {
    let p = provider_config_path();
    if p.exists() {
        std::fs::remove_file(&p).map_err(|e| format!("Failed removing {}: {e}", p.display()))?;
    }
    Ok(())
}

pub fn discover_digitorn_gateway_key() -> Option<String> {
    if let Ok(v) = std::env::var("DIGITORN_GATEWAY_KEY") {
        let s = v.trim();
        if !s.is_empty() {
            return Some(s.to_string());
        }
    }
    let home = std::env::var("HOME").ok()?;
    let p = PathBuf::from(home).join(".config/digitorn/gateway-key");
    std::fs::read_to_string(p)
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
}

pub fn discover_vercel_gateway_key() -> Option<String> {
    if let Ok(v) = std::env::var("AI_GATEWAY_API_KEY") {
        let s = v.trim();
        if !s.is_empty() {
            return Some(s.to_string());
        }
    }
    let home = std::env::var("HOME").ok()?;
    let p = PathBuf::from(home).join(".config/digitorn/vercel-ai-gateway.env");
    let raw = std::fs::read_to_string(p).ok()?;
    for line in raw.lines() {
        let trimmed = line.trim();
        if let Some(rest) = trimmed.strip_prefix("AI_GATEWAY_API_KEY=") {
            let clean = rest.trim().trim_matches('"').trim_matches('\'').trim();
            if !clean.is_empty() {
                return Some(clean.to_string());
            }
        }
    }
    None
}

pub fn active_provider_name() -> String {
    load_stored_provider()
        .map(|p| p.provider)
        .unwrap_or_else(|| "nzela".to_string())
}

pub fn active_provider_name_for_runtime(base_url: &str) -> String {
    if discover_tide_dev_gateway_url_for_runtime(base_url).is_some() {
        return "tide-dev".to_string();
    }
    active_provider_name()
}

pub fn active_gateway_url() -> String {
    if let Ok(v) = std::env::var("NZELA_GATEWAY_URL") {
        let s = v.trim();
        if !s.is_empty() {
            return s.to_string();
        }
    }
    if let Ok(v) = std::env::var("TIDE_LLM_BASE_URL") {
        let s = v.trim();
        if !s.is_empty() {
            return s.to_string();
        }
    }
    if let Some(p) = load_stored_provider() {
        let s = p.gateway_url.trim();
        if !s.is_empty() {
            return s.to_string();
        }
    }
    String::new()
}

pub fn active_gateway_url_for_runtime(base_url: &str) -> String {
    if let Some(dev_gw) = discover_tide_dev_gateway_url_for_runtime(base_url) {
        return dev_gw;
    }
    active_gateway_url()
}

pub fn is_tide_dev_runtime_url(base_url: &str) -> bool {
    discover_tide_dev_gateway_url_for_runtime(base_url).is_some()
}

/// Checks whether `base_url` matches the currently running `tide dev` stack (`~/.tide/dev/dev.json`),
/// returning its local `tide-gateway` URL (`http://127.0.0.1:<gateway_port>`).
pub fn discover_tide_dev_gateway_url_for_runtime(base_url: &str) -> Option<String> {
    let addr = extract_socket_addr(base_url)?;
    let port: u16 = addr.rsplit(':').next()?.parse().ok()?;
    let dev_state_path = tide_home_dir().join("dev").join("dev.json");
    if let Ok(raw) = std::fs::read_to_string(&dev_state_path) {
        if let Ok(val) = serde_json::from_str::<serde_json::Value>(&raw) {
            let rt_port = val
                .get("runtime_port")
                .and_then(serde_json::Value::as_u64)? as u16;
            let gw_port = val
                .get("gateway_port")
                .and_then(serde_json::Value::as_u64)? as u16;
            let rt_pid = val
                .get("runtime_pid")
                .and_then(serde_json::Value::as_u64)
                .unwrap_or(0) as u32;
            if rt_port == port && gw_port > 0 && (rt_pid == 0 || process_is_alive(rt_pid)) {
                return Some(format!("http://127.0.0.1:{gw_port}"));
            }
        }
    }
    None
}

pub fn tide_dev_admin_key() -> Option<String> {
    std::fs::read_to_string(
        tide_home_dir()
            .join("dev")
            .join("secrets")
            .join("admin.key"),
    )
    .ok()
    .map(|s| s.trim().to_string())
    .filter(|s| !s.is_empty())
}

pub fn pick_gateway_model(listed: &[String], wanted: Option<&str>) -> Option<String> {
    let wanted = wanted.map(str::trim).filter(|w| !w.is_empty());
    match wanted {
        Some(w) if listed.iter().any(|m| m == w) => Some(w.to_string()),
        _ => listed.first().cloned(),
    }
}

pub fn active_gateway_api_key() -> Option<String> {
    for var in ["TIDE_LLM_API_KEY", "NZELA_API_KEY", "OPENAI_API_KEY"] {
        if let Ok(v) = std::env::var(var) {
            let s = v.trim();
            if !s.is_empty() {
                return Some(s.to_string());
            }
        }
    }
    if let Some(p) = load_stored_provider() {
        if let Some(k) = p.api_key {
            let s = k.trim();
            if !s.is_empty() {
                return Some(s.to_string());
            }
        }
        if p.provider.eq_ignore_ascii_case("digitorn") {
            if let Some(k) = discover_digitorn_gateway_key() {
                return Some(k);
            }
        }
        if p.provider.eq_ignore_ascii_case("vercel") {
            if let Some(k) = discover_vercel_gateway_key() {
                return Some(k);
            }
        }
    }
    let home = std::env::var("HOME").ok()?;
    std::fs::read_to_string(PathBuf::from(home).join(".config/nzela/gateway-key"))
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
}

pub fn load_persisted_unread(agent: &str) -> BTreeSet<String> {
    let path = unread_state_path(agent);
    let Ok(raw) = std::fs::read_to_string(path) else {
        return BTreeSet::new();
    };
    serde_json::from_str::<Vec<String>>(&raw)
        .map(|items| items.into_iter().filter(|s| !s.is_empty()).collect())
        .unwrap_or_default()
}

pub fn save_persisted_unread(agent: &str, unread: &BTreeSet<String>) {
    let dir = config_dir();
    if std::fs::create_dir_all(&dir).is_err() {
        return;
    }
    let list: Vec<&String> = unread.iter().collect();
    if let Ok(raw) = serde_json::to_string(&list) {
        let _ = std::fs::write(unread_state_path(agent), raw);
    }
}

pub fn normalize_base_url(raw: &str) -> String {
    let trimmed = raw.trim().trim_end_matches('/');
    if trimmed.is_empty() {
        return DEFAULT_BASE_URL.to_string();
    }
    if trimmed.ends_with("/v1") {
        trimmed.to_string()
    } else {
        format!("{trimmed}/v1")
    }
}

pub fn strip_v1_suffix(base_url: &str) -> String {
    let trimmed = base_url.trim().trim_end_matches('/');
    trimmed
        .strip_suffix("/v1")
        .unwrap_or(trimmed)
        .trim_end_matches('/')
        .to_string()
}

/// Discovers an active TideRT daemon URL matching `clients/cli/internal/client/discovery.go`:
/// 1. `TIDE_URL` / `TIDE_API_URL` env vars
/// 2. `~/.tide/daemon.json` (live PID + TCP reachable)
/// 3. `~/.tide/dev/runtime/daemon.json` or `~/.tide/dev/dev.json` (`tide dev` stack, live PID + TCP reachable)
/// 4. Saved non-loopback remote URL (from `tide login --url https://...`)
/// 5. `~/.tide/config.yaml` (`server.host` / `server.port` with `${VAR:-default}` expansion) when reachable
/// 6. Managed standalone daemon (`127.0.0.1:18920`) or fallback to `127.0.0.1:18920` (auto-started on demand)
pub fn discover_daemon_base_url(stored_base_url: Option<&str>) -> String {
    for env_key in ["TIDE_URL", "TIDE_API_URL"] {
        if let Ok(val) = std::env::var(env_key) {
            if !val.trim().is_empty() {
                return normalize_base_url(&val);
            }
        }
    }
    if let Some(port_url) = discover_from_daemon_json() {
        let norm = normalize_base_url(&port_url);
        if tcp_reachable(&norm) {
            return norm;
        }
    }
    if let Some(saved) = stored_base_url.filter(|s| !s.trim().is_empty() && !is_loopback_url(s)) {
        return normalize_base_url(saved);
    }
    if let Some(cfg_url) = discover_from_tide_config_yaml() {
        let norm = normalize_base_url(&cfg_url);
        if tcp_reachable(&norm) {
            return norm;
        }
    }
    for candidate in ["http://127.0.0.1:18920/v1", "http://127.0.0.1:8000/v1"] {
        if tcp_reachable(candidate) {
            return candidate.to_string();
        }
    }
    stored_base_url
        .filter(|s| !s.trim().is_empty())
        .map(normalize_base_url)
        .unwrap_or_else(|| DEFAULT_BASE_URL.to_string())
}

pub fn explicit_url_configured(cli_url: Option<&str>) -> bool {
    if cli_url.is_some_and(|s| !s.trim().is_empty()) {
        return true;
    }
    ["TIDE_URL", "TIDE_API_URL"]
        .iter()
        .any(|k| std::env::var(k).ok().is_some_and(|v| !v.trim().is_empty()))
}

pub fn process_is_alive(pid: u32) -> bool {
    if pid == 0 {
        return false;
    }
    #[cfg(target_os = "linux")]
    {
        Path::new(&format!("/proc/{pid}")).exists()
    }
    #[cfg(all(unix, not(target_os = "linux")))]
    {
        Command::new("kill")
            .args(["-0", &pid.to_string()])
            .stdout(std::process::Stdio::null())
            .stderr(std::process::Stdio::null())
            .status()
            .is_ok_and(|s| s.success())
    }
    #[cfg(not(unix))]
    {
        let _ = pid;
        true
    }
}

fn discover_from_daemon_json() -> Option<String> {
    let candidates = [
        tide_home_dir().join("daemon.json"),
        tide_home_dir()
            .join("dev")
            .join("runtime")
            .join("daemon.json"),
        config_dir().join("daemon.json"),
    ];
    for p in candidates {
        let Ok(raw) = std::fs::read_to_string(&p) else {
            continue;
        };
        let Ok(val) = serde_json::from_str::<serde_json::Value>(&raw) else {
            continue;
        };
        if let Some(pid) = val.get("pid").and_then(serde_json::Value::as_u64) {
            if pid > 0 && !process_is_alive(pid as u32) {
                continue;
            }
        }
        let Some(port) = val.get("port").and_then(serde_json::Value::as_u64) else {
            continue;
        };
        if port == 0 {
            continue;
        }
        let host = val
            .get("host")
            .and_then(serde_json::Value::as_str)
            .unwrap_or("127.0.0.1");
        let clean_host = match host.trim() {
            "" | "0.0.0.0" | "::" | "[::]" => "127.0.0.1",
            other => other,
        };
        let candidate = format!("http://{clean_host}:{port}");
        if tcp_reachable(&candidate) {
            return Some(candidate);
        }
    }

    // Also check `~/.tide/dev/dev.json` written by `tide dev`
    let dev_json = tide_home_dir().join("dev").join("dev.json");
    if let Ok(raw) = std::fs::read_to_string(&dev_json) {
        if let Ok(val) = serde_json::from_str::<serde_json::Value>(&raw) {
            let pid = val
                .get("runtime_pid")
                .and_then(serde_json::Value::as_u64)
                .unwrap_or(0) as u32;
            let port = val
                .get("runtime_port")
                .and_then(serde_json::Value::as_u64)
                .unwrap_or(0);
            if port > 0 && (pid == 0 || process_is_alive(pid)) {
                let candidate = format!("http://127.0.0.1:{port}");
                if tcp_reachable(&candidate) {
                    return Some(candidate);
                }
            }
        }
    }
    None
}

pub fn expand_shell_env_vars(input: &str) -> String {
    let mut out = String::with_capacity(input.len());
    let bytes = input.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if i + 2 < bytes.len() && bytes[i] == b'$' && bytes[i + 1] == b'{' {
            if let Some(rel_end) = input[i + 2..].find('}') {
                let expr = &input[i + 2..i + 2 + rel_end];
                let (var_name, default_val) = match expr.split_once(":-") {
                    Some((k, def)) => (k.trim(), def),
                    None => (expr.trim(), ""),
                };
                if let Ok(got) = std::env::var(var_name) {
                    if !got.is_empty() {
                        out.push_str(&got);
                    } else {
                        out.push_str(default_val);
                    }
                } else {
                    out.push_str(default_val);
                }
                i += 2 + rel_end + 1;
                continue;
            }
        }
        if let Some(ch) = input[i..].chars().next() {
            out.push(ch);
            i += ch.len_utf8();
        } else {
            break;
        }
    }
    out
}

pub fn discover_from_tide_config_yaml() -> Option<String> {
    let cfg_path = tide_home_dir().join("config.yaml");
    let raw = std::fs::read_to_string(cfg_path).ok()?;
    let mut in_server = false;
    let mut cfg_host: Option<String> = None;
    let mut cfg_port: Option<String> = None;

    for line in raw.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        let indent = line.chars().take_while(|c| *c == ' ').count();
        if indent == 0 {
            in_server = trimmed == "server:" || trimmed.starts_with("server:");
            continue;
        }
        if in_server {
            if let Some(rest) = trimmed.strip_prefix("host:") {
                let v = rest
                    .split(" #")
                    .next()
                    .unwrap_or(rest)
                    .trim()
                    .trim_matches('"')
                    .trim_matches('\'');
                cfg_host = Some(expand_shell_env_vars(v));
            } else if let Some(rest) = trimmed.strip_prefix("port:") {
                let v = rest
                    .split(" #")
                    .next()
                    .unwrap_or(rest)
                    .trim()
                    .trim_matches('"')
                    .trim_matches('\'');
                cfg_port = Some(expand_shell_env_vars(v));
            }
        }
    }

    let host = std::env::var("TIDE_SERVER__HOST")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .or(cfg_host)
        .unwrap_or_else(|| "127.0.0.1".to_string());
    let port = std::env::var("TIDE_SERVER__PORT")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .or(cfg_port)?;
    let port_trimmed = port.trim();
    if port_trimmed.is_empty() {
        return None;
    }
    let clean_host = match host.trim() {
        "" | "0.0.0.0" | "::" | "[::]" => "127.0.0.1",
        other => other,
    };
    Some(format!("http://{clean_host}:{port_trimmed}"))
}

pub fn is_loopback_url(url: &str) -> bool {
    let rest = url
        .strip_prefix("http://")
        .or_else(|| url.strip_prefix("https://"))
        .unwrap_or(url);
    let host_port = rest.split('/').next().unwrap_or("");
    host_port.starts_with("127.0.0.1")
        || host_port.starts_with("localhost")
        || host_port.starts_with("[::1]")
}

pub fn tcp_reachable(url: &str) -> bool {
    let Some(addr) = extract_socket_addr(url) else {
        return false;
    };
    let Ok(sock_addrs) = std::net::ToSocketAddrs::to_socket_addrs(&addr.as_str()) else {
        return false;
    };
    for sa in sock_addrs {
        if TcpStream::connect_timeout(&sa, Duration::from_millis(180)).is_ok() {
            return true;
        }
    }
    false
}

pub fn extract_socket_addr(url: &str) -> Option<String> {
    let (default_port, rest) = if let Some(r) = url.strip_prefix("http://") {
        (80u16, r)
    } else if let Some(r) = url.strip_prefix("https://") {
        (443u16, r)
    } else {
        (80u16, url)
    };
    let host_port = rest.split('/').next()?;
    if host_port.is_empty() {
        return None;
    }
    let normalized = host_port.replace("localhost", "127.0.0.1");
    if normalized.contains(':') {
        Some(normalized)
    } else {
        Some(format!("{normalized}:{default_port}"))
    }
}

pub fn read_git_config(key: &str) -> Option<String> {
    let out = Command::new("git")
        .args(["config", "--get", key])
        .output()
        .ok()?;
    if !out.status.success() {
        return None;
    }
    let val = String::from_utf8_lossy(&out.stdout).trim().to_string();
    if val.is_empty() {
        None
    } else {
        Some(val)
    }
}

pub fn local_developer_identity() -> (String, String, Option<String>) {
    let git_name = read_git_config("user.name")
        .or_else(|| std::env::var("USER").ok())
        .unwrap_or_else(|| "developer".to_string());
    let git_email = read_git_config("user.email");
    let raw_user = std::env::var("USER").unwrap_or_else(|_| git_name.clone());
    let user_id: String = raw_user
        .to_lowercase()
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || "._-".contains(*c))
        .take(64)
        .collect();
    let user_id = if user_id.is_empty() {
        "developer".to_string()
    } else {
        user_id
    };
    (user_id, git_name, git_email)
}

/// Inspects `.git/HEAD` (including git worktrees where `.git` is a file pointing to `gitdir: ...`)
/// locally in <0.1ms so the status bar shows the Git branch immediately even before the first HTTP call.
pub fn detect_local_git_branch(workdir: &Path) -> Option<String> {
    let mut cursor = Some(workdir);
    while let Some(dir) = cursor {
        let dot_git = dir.join(".git");
        if dot_git.is_dir() {
            return parse_git_head_file(&dot_git.join("HEAD"));
        }
        if dot_git.is_file() {
            if let Ok(raw) = std::fs::read_to_string(&dot_git) {
                if let Some(gitdir) = raw.lines().find_map(|l| l.strip_prefix("gitdir:")) {
                    let target = PathBuf::from(gitdir.trim());
                    let resolved = if target.is_absolute() {
                        target
                    } else {
                        dir.join(target)
                    };
                    return parse_git_head_file(&resolved.join("HEAD"));
                }
            }
        }
        cursor = dir.parent();
    }
    None
}

fn parse_git_head_file(head_path: &Path) -> Option<String> {
    let raw = std::fs::read_to_string(head_path).ok()?;
    let trimmed = raw.trim();
    if let Some(reference) = trimmed.strip_prefix("ref: ") {
        let branch = reference
            .strip_prefix("refs/heads/")
            .unwrap_or(reference)
            .trim();
        if !branch.is_empty() {
            return Some(branch.to_string());
        }
    }
    if trimmed.len() >= 7 {
        return Some(trimmed[..7].to_string());
    }
    None
}

pub fn discover_local_dev_project_key(workdir: &Path) -> Option<String> {
    discover_local_dev_project_key_for_url(DEFAULT_BASE_URL, workdir)
}

pub fn discover_local_dev_project_key_for_url(base_url: &str, workdir: &Path) -> Option<String> {
    discover_local_dev_project_keys_for_url(base_url, workdir)
        .into_iter()
        .next()
}

pub fn discover_local_dev_project_keys_for_url(base_url: &str, workdir: &Path) -> Vec<String> {
    for env_key in ["TIDE_PROJECT_SECRET_KEY", "TIDE_SECRET_KEY"] {
        if let Ok(key) = std::env::var(env_key) {
            let trimmed = key.trim();
            if !trimmed.is_empty() {
                return vec![trimmed.to_string()];
            }
        }
    }

    let mut candidates: Vec<PathBuf> = Vec::new();
    let is_dev_stack = is_tide_dev_runtime_url(base_url);
    let is_port_8000 = extract_socket_addr(base_url).is_some_and(|addr| addr.ends_with(":8000"));
    if is_dev_stack {
        let key_file = tide_home_dir()
            .join("dev")
            .join("secrets")
            .join("project.key");
        if let Ok(raw) = std::fs::read_to_string(&key_file) {
            let trimmed = raw.trim().to_string();
            if !trimmed.is_empty() {
                return vec![trimmed];
            }
        }
        let tide_dev_cfg = tide_home_dir()
            .join("dev")
            .join("runtime")
            .join("config.yaml");
        if let Ok(raw) = std::fs::read_to_string(&tide_dev_cfg) {
            if let Some(pk) = extract_yaml_scalar(&raw, "project_secret_key") {
                return vec![pk];
            }
        }
        return Vec::new();
    }
    if is_port_8000 {
        candidates.push(
            tide_home_dir()
                .join("dev")
                .join("secrets")
                .join("project.key"),
        );
    }

    let managed_running = config_dir().join("daemon").join("tided.pid").is_file();
    if managed_running && !is_port_8000 {
        candidates.push(config_dir().join("dev-project-key"));
    }

    let mut cur = Some(workdir.to_path_buf());
    for _ in 0..4 {
        if let Some(dir) = cur {
            candidates.push(dir.join(".tide-data").join("dev-project-key"));
            candidates.push(
                dir.join("tidecode")
                    .join(".tide-data")
                    .join("dev-project-key"),
            );
            cur = dir.parent().map(Path::to_path_buf);
        } else {
            break;
        }
    }
    if let Ok(root) = std::env::var("TIDECODE_ROOT") {
        candidates.push(
            PathBuf::from(root)
                .join(".tide-data")
                .join("dev-project-key"),
        );
    }
    candidates.push(config_dir().join("dev-project-key"));
    candidates.push(tide_home_dir().join("dev-project-key"));
    if !is_port_8000 {
        if let Ok(home) = std::env::var("HOME") {
            let h = PathBuf::from(home);
            candidates.push(
                h.join("sandbox")
                    .join("tidecode")
                    .join(".tide-data")
                    .join("dev-project-key"),
            );
        }
    }

    let mut keys = Vec::new();
    for path in candidates {
        if let Ok(raw) = std::fs::read_to_string(&path) {
            let trimmed = raw.trim().to_string();
            if !trimmed.is_empty() && !keys.contains(&trimmed) {
                keys.push(trimmed);
            }
        }
    }
    keys
}

fn extract_yaml_scalar(yaml: &str, key: &str) -> Option<String> {
    let needle = format!("{key}:");
    for line in yaml.lines() {
        let trimmed = line.trim();
        if let Some(rest) = trimmed.strip_prefix(&needle) {
            let val = rest.trim().trim_matches('"').trim_matches('\'').trim();
            if !val.is_empty() {
                return Some(val.to_string());
            }
        }
    }
    None
}

/// Mints a local user token (`eut_...`) with `allow_workdir: true` against a local `127.0.0.1` / `localhost`
/// TideRT daemon when `.tide-data/dev-project-key` is present, matching Nzela Code Studio's developer identity.
pub fn try_mint_local_dev_token(
    base_url: &str,
    workdir: &Path,
) -> Option<(String, String, String)> {
    if !is_loopback_url(base_url) {
        return None;
    }
    let addr = extract_socket_addr(base_url)?;
    let secret_keys = discover_local_dev_project_keys_for_url(base_url, workdir);
    if secret_keys.is_empty() {
        return None;
    }
    let (user_id, git_name, git_email) = local_developer_identity();

    let mut payload = serde_json::json!({
        "name": git_name,
        "claims": {
            "provider": "local",
            "handle": user_id,
            "surface": "terminal"
        }
    });
    if let Some(email) = git_email {
        if email.contains('@') {
            payload["email"] = serde_json::Value::String(email);
        }
    }
    let user_body = payload.to_string();

    for secret_key in secret_keys {
        let _ = local_http_json(
            &addr,
            "PUT",
            &format!("/v1/users/{user_id}"),
            &secret_key,
            &user_body,
        );
        let Some(resp) = local_http_json(
            &addr,
            "POST",
            &format!("/v1/users/{user_id}/token"),
            &secret_key,
            r#"{"ttl":86400,"allow_workdir":true}"#,
        ) else {
            continue;
        };
        let Ok(parsed) = serde_json::from_str::<serde_json::Value>(&resp) else {
            continue;
        };
        let Some(token) = parsed
            .get("token")
            .and_then(serde_json::Value::as_str)
            .map(str::trim)
            .filter(|t| !t.is_empty())
        else {
            continue;
        };
        return Some((
            token.to_string(),
            format!("{git_name} (@{user_id})"),
            user_id,
        ));
    }
    None
}

pub fn local_http_json(
    addr: &str,
    method: &str,
    path: &str,
    bearer: &str,
    body: &str,
) -> Option<String> {
    let mut stream = TcpStream::connect(addr).ok()?;
    let _ = stream.set_read_timeout(Some(Duration::from_secs(4)));
    let _ = stream.set_write_timeout(Some(Duration::from_secs(4)));
    let auth_header = if bearer.trim().is_empty() {
        String::new()
    } else {
        format!("Authorization: Bearer {}\r\n", bearer.trim())
    };
    let req = format!(
        "{method} {path} HTTP/1.1\r\nHost: {addr}\r\n{auth_header}Content-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
        body.len()
    );
    stream.write_all(req.as_bytes()).ok()?;
    let mut raw = String::new();
    stream.read_to_string(&mut raw).ok()?;
    let (head, payload) = raw.split_once("\r\n\r\n")?;
    let ok = head.lines().next().is_some_and(|line| {
        line.contains(" 200 ") || line.contains(" 201 ") || line.contains(" 204 ")
    });
    if ok {
        Some(payload.to_string())
    } else {
        None
    }
}

pub fn abbreviate_workdir(workdir: &str) -> String {
    if let Ok(home) = std::env::var("HOME") {
        let trimmed_home = home.trim_end_matches('/');
        if !trimmed_home.is_empty() && workdir == trimmed_home {
            return "~".to_string();
        }
        let prefix = format!("{trimmed_home}/");
        if let Some(rest) = workdir.strip_prefix(&prefix) {
            return format!("~/{rest}");
        }
    }
    workdir.to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_model_comes_from_the_gateway_never_from_a_built_in_default() {
        let listed = vec!["qwen2.5:7b".to_string(), "llama3.2".to_string()];
        assert_eq!(
            pick_gateway_model(&listed, None).as_deref(),
            Some("qwen2.5:7b")
        );
        assert_eq!(
            pick_gateway_model(&listed, Some("llama3.2")).as_deref(),
            Some("llama3.2")
        );
        assert_eq!(
            pick_gateway_model(&listed, Some("deepseek/deepseek-v4.1-flash")).as_deref(),
            Some("qwen2.5:7b")
        );
        assert_eq!(
            pick_gateway_model(&[], Some("deepseek/deepseek-v4.1-flash")),
            None
        );
    }
}
