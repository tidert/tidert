use std::io::{Read, Write};
use std::net::TcpListener;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::{Duration, Instant, SystemTime};

use serde_json::Value;

use crate::config::{
    active_gateway_api_key, active_gateway_url, config_dir, discover_local_dev_project_key,
    is_loopback_url, load_stored_provider, local_developer_identity, local_http_json,
    strip_v1_suffix, tcp_reachable, tide_home_dir, DEFAULT_DIGITORN_MODEL_ID, DEFAULT_MODEL_ID,
    DEFAULT_NZELA_GATEWAY_URL, DEFAULT_NZELA_ISSUER_URL,
};
use crate::crypto::{generate_pkce_pair, mcp_oauth_cookie_name, random_token_url_safe};

/// Checks if a CLI argument points to a local `app.yaml` / `.yml` file or a directory containing `app.yaml`.
pub fn resolve_app_yaml_target(candidate: &Path) -> Option<(PathBuf, PathBuf)> {
    if candidate.is_file() {
        let name = candidate.file_name()?.to_str()?;
        if name.ends_with(".yaml") || name.ends_with(".yml") {
            let abs = std::fs::canonicalize(candidate).ok()?;
            let dir = abs.parent()?.to_path_buf();
            return Some((dir, abs));
        }
    } else if candidate.is_dir() {
        for fname in ["app.yaml", "app.yml"] {
            let yaml = candidate.join(fname);
            if yaml.is_file() {
                let abs_yaml = std::fs::canonicalize(&yaml).ok()?;
                let abs_dir = abs_yaml.parent()?.to_path_buf();
                return Some((abs_dir, abs_yaml));
            }
        }
    }
    None
}

/// Extracts `app.app_id` (and `app.name`) from an `app.yaml` file without pulling a heavy YAML crate.
pub fn parse_app_id_from_yaml(yaml_path: &Path) -> Option<(String, Option<String>)> {
    let raw = std::fs::read_to_string(yaml_path).ok()?;
    let mut in_app_block = false;
    let mut app_id: Option<String> = None;
    let mut app_name: Option<String> = None;

    for line in raw.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        let indent = line.chars().take_while(|c| *c == ' ').count();
        if indent == 0 {
            in_app_block = trimmed == "app:" || trimmed.starts_with("app:");
            continue;
        }
        if in_app_block {
            if let Some(rest) = trimmed
                .strip_prefix("app_id:")
                .or_else(|| trimmed.strip_prefix("id:"))
            {
                let clean = unquote_yaml_scalar(rest);
                if !clean.is_empty() {
                    app_id = Some(clean);
                }
            } else if let Some(rest) = trimmed.strip_prefix("name:") {
                let clean = unquote_yaml_scalar(rest);
                if !clean.is_empty() {
                    app_name = Some(clean);
                }
            }
        }
    }
    app_id.map(|id| (id, app_name))
}

fn unquote_yaml_scalar(raw: &str) -> String {
    let without_comment = match raw.find(" #") {
        Some(idx) => &raw[..idx],
        None => raw,
    };
    without_comment
        .trim()
        .trim_matches('"')
        .trim_matches('\'')
        .trim()
        .to_string()
}

/// Locates an installed `tided` or `nzela-tided` binary on the machine.
pub fn find_tided_binary(workdir: &Path) -> Option<PathBuf> {
    if let Ok(explicit) = std::env::var("TIDED_BIN") {
        let p = PathBuf::from(explicit.trim());
        if p.is_file() {
            return Some(p);
        }
    }

    let mut candidates: Vec<PathBuf> = Vec::new();
    candidates.push(workdir.join(".tide-bin").join("tided"));
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            candidates.push(dir.join("nzela-tided"));
            candidates.push(dir.join("tided"));
        }
    }
    if let Ok(home) = std::env::var("HOME") {
        let h = PathBuf::from(home);
        candidates.push(h.join(".local").join("tide").join("current").join("tided"));
        candidates.push(h.join(".local").join("bin").join("tided"));
        candidates.push(h.join(".local").join("bin").join("nzela-tided"));
        candidates.push(h.join(".tide").join("bin").join("tided"));
        candidates.push(
            h.join("sandbox")
                .join("tidecode")
                .join(".tide-bin")
                .join("tided"),
        );
    }
    candidates.push(PathBuf::from("/usr/local/bin/tided"));
    candidates.push(PathBuf::from("/usr/local/bin/nzela-tided"));
    candidates.push(PathBuf::from("/usr/bin/tided"));
    candidates.push(PathBuf::from("/usr/bin/nzela-tided"));
    candidates.push(PathBuf::from("/usr/lib/Nzela Code/nzela-tided"));

    if let Ok(path_env) = std::env::var("PATH") {
        for entry in std::env::split_paths(&path_env) {
            candidates.push(entry.join("tided"));
            candidates.push(entry.join("nzela-tided"));
        }
    }

    candidates.into_iter().find(|p| p.is_file())
}

pub fn managed_daemon_dir() -> PathBuf {
    config_dir().join("daemon")
}

pub fn managed_daemon_log_path() -> PathBuf {
    managed_daemon_dir().join("tided.log")
}

pub fn managed_daemon_pid_path() -> PathBuf {
    managed_daemon_dir().join("tided.pid")
}

pub fn managed_project_key_path() -> PathBuf {
    config_dir().join("dev-project-key")
}

/// Ensures a local `tided` daemon is reachable on `base_url` (when `base_url` is loopback).
/// If not running yet, generates a clean local `runtime.yaml` + project key and starts `tided` in background.
pub fn ensure_local_daemon(base_url: &str, workdir: &Path) -> Result<Option<String>, String> {
    if !is_loopback_url(base_url) {
        return Ok(None);
    }
    if tcp_reachable(base_url) {
        return Ok(discover_local_dev_project_key(workdir));
    }

    let Some(tided_bin) = find_tided_binary(workdir) else {
        return Err(format!(
            "Local TideRT daemon is not running at {} and no `tided` / `nzela-tided` binary was found on PATH.",
            strip_v1_suffix(base_url)
        ));
    };

    let daemon_dir = managed_daemon_dir();
    let apps_dir = daemon_dir.join("apps");
    let data_dir = daemon_dir.join("data");
    let sessions_dir = daemon_dir.join("sessions");
    std::fs::create_dir_all(&apps_dir)
        .map_err(|e| format!("Cannot create daemon apps dir: {e}"))?;
    std::fs::create_dir_all(&data_dir)
        .map_err(|e| format!("Cannot create daemon data dir: {e}"))?;
    std::fs::create_dir_all(&sessions_dir)
        .map_err(|e| format!("Cannot create daemon sessions dir: {e}"))?;

    let port: u16 = strip_v1_suffix(base_url)
        .rsplit(':')
        .next()
        .and_then(|p| p.parse().ok())
        .unwrap_or(18920);

    let mut install_block = String::new();
    let mut default_bundled_app: Vec<PathBuf> = vec![workdir.join("agents").join("tide-build")];
    if let Ok(emb) = crate::bundled_agent::ensure_embedded_default_agent_bundle() {
        default_bundled_app.push(emb);
    }
    default_bundled_app.push(tide_home_dir().join("apps").join("tide-build"));
    for candidate in default_bundled_app {
        if candidate.join("app.yaml").is_file() {
            install_block = format!("  install:\n    - \"{}\"\n", candidate.display());
            break;
        }
    }

    let stored_provider = load_stored_provider();
    let env_llm_key = std::env::var("TIDE_LLM_API_KEY")
        .or_else(|_| std::env::var("NZELA_API_KEY"))
        .or_else(|_| std::env::var("OPENAI_API_KEY"))
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty());

    let is_byok_mode =
        env_llm_key.is_some() || stored_provider.as_ref().is_some_and(|p| p.byok_mode);

    let gateway_url = active_gateway_url();
    let gateway_root = gateway_url
        .trim()
        .trim_end_matches('/')
        .trim_end_matches("/v1")
        .to_string();
    let resolved_key = env_llm_key.or_else(active_gateway_api_key);

    let llm_base = if is_byok_mode {
        std::env::var("TIDE_LLM_BASE_URL")
            .ok()
            .filter(|s| !s.trim().is_empty())
            .or_else(|| {
                stored_provider.as_ref().map(|p| {
                    let g = p.gateway_url.trim().trim_end_matches('/');
                    if g.ends_with("/v1") {
                        g.to_string()
                    } else {
                        format!("{g}/v1")
                    }
                })
            })
            .unwrap_or_else(|| format!("{DEFAULT_NZELA_GATEWAY_URL}/v1"))
    } else {
        String::new()
    };

    let default_provider_model = stored_provider
        .as_ref()
        .and_then(|p| p.default_model.clone())
        .filter(|s| !s.trim().is_empty())
        .unwrap_or_else(|| {
            if stored_provider
                .as_ref()
                .is_some_and(|p| p.provider.eq_ignore_ascii_case("digitorn"))
            {
                DEFAULT_DIGITORN_MODEL_ID.to_string()
            } else {
                DEFAULT_MODEL_ID.to_string()
            }
        });

    let llm_model = std::env::var("TIDE_LLM_MODEL")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .unwrap_or(default_provider_model);
    let llm_key = if is_byok_mode {
        resolved_key.clone().unwrap_or_default()
    } else {
        String::new()
    };

    let auth_block = if !is_byok_mode {
        format!(
            "auth:\n  enabled: false\n  account_gateway_tokens: true\n  refresh_url: \"{DEFAULT_NZELA_ISSUER_URL}/auth/v1/refresh\"\n"
        )
    } else {
        "auth:\n  enabled: false\n".to_string()
    };

    let db_dsn = data_dir.join("tide.db");
    let db_existed = db_dsn.is_file();
    let cfg_path = daemon_dir.join("runtime.yaml");
    let yaml = format!(
        "server:\n  host: 127.0.0.1\n  port: {port}\n  public_base_url: http://127.0.0.1:{port}\npublic_api:\n  enabled: true\nsessions:\n  root: \"{}\"\n  fsync: false\ndatabase:\n  driver: sqlite\n  dsn: \"{}\"\napps:\n  root: \"{}\"\n  env:\n    all: true\n{install_block}background:\n  manage: false\nvoice:\n  manage: false\nworkers:\n  embeddings:\n    disabled: true\n  llm:\n    gateway_url: \"{gateway_root}\"\n{auth_block}logging:\n  level: info\n  format: text\n",
        sessions_dir.display(),
        db_dsn.display(),
        apps_dir.display()
    );
    std::fs::write(&cfg_path, yaml).map_err(|e| format!("Failed writing runtime.yaml: {e}"))?;

    let project_key = refresh_managed_project_key(workdir, &[], !db_existed)?;

    let log_file = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(managed_daemon_log_path())
        .map_err(|e| format!("Cannot open daemon log: {e}"))?;
    let log_err = log_file
        .try_clone()
        .map_err(|e| format!("Cannot clone daemon log handle: {e}"))?;

    let mut cmd = Command::new(&tided_bin);
    cmd.args(["-config", &cfg_path.to_string_lossy(), "run"])
        .env(
            "TIDE_SANDBOX",
            std::env::var("TIDE_SANDBOX").unwrap_or_else(|_| "off".into()),
        )
        .env(
            "TIDE_EGRESS_GUARD",
            std::env::var("TIDE_EGRESS_GUARD").unwrap_or_else(|_| "0".into()),
        )
        .env("TIDE_LLM_BASE_URL", llm_base)
        .env("TIDE_LLM_MODEL", llm_model)
        .env("TIDE_LLM_API_KEY", llm_key)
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
        .map_err(|e| format!("Failed spawning {}: {e}", tided_bin.display()))?;

    let _ = std::fs::write(managed_daemon_pid_path(), format!("{}\n", child.id()));

    let deadline = Instant::now() + Duration::from_secs(8);
    while Instant::now() < deadline {
        if tcp_reachable(base_url) {
            let addr = format!("127.0.0.1:{port}");
            let byok_body = if is_byok_mode {
                r#"{"enabled":true}"#
            } else {
                r#"{"enabled":false}"#
            };
            let _ = local_http_json(&addr, "PUT", "/api/apps/tide-build/byok", "", byok_body);
            let _ = local_http_json(&addr, "PUT", "/api/apps/tidecode/byok", "", byok_body);
            if !is_byok_mode && stored_provider.is_none() {
                if let Some(ref gw_api_key) = resolved_key {
                    let (user_id, _, _) = local_developer_identity();
                    let body = serde_json::json!({ "api_key": gw_api_key }).to_string();
                    let _ = local_http_json(
                        &addr,
                        "PUT",
                        &format!("/v1/users/{user_id}/account-session"),
                        &project_key,
                        &body,
                    );
                }
            }
            return Ok(Some(project_key));
        }
        std::thread::sleep(Duration::from_millis(80));
    }

    Err(format!(
        "Timed out waiting for local TideRT daemon on {}. Inspect logs: {}",
        strip_v1_suffix(base_url),
        managed_daemon_log_path().display()
    ))
}

/// Safely restarts ONLY the `tidecode`-managed local `tided` daemon (recorded in `~/.config/tidecode/daemon/tided.pid`)
/// so a newly chosen LLM gateway/provider takes effect immediately. Never touches unmanaged daemons (e.g. port 8000).
pub fn restart_managed_local_daemon(
    base_url: &str,
    workdir: &Path,
) -> Result<Option<String>, String> {
    if !is_loopback_url(base_url) {
        return Ok(None);
    }
    let pid_path = managed_daemon_pid_path();
    if let Ok(raw_pid) = std::fs::read_to_string(&pid_path) {
        if let Ok(pid) = raw_pid.trim().parse::<u32>() {
            let verified = if cfg!(target_os = "linux") {
                std::fs::read(format!("/proc/{pid}/cmdline"))
                    .ok()
                    .map(|b| String::from_utf8_lossy(&b).to_string())
                    .is_some_and(|cmd| cmd.contains("tided") && cmd.contains("tidecode/daemon"))
            } else {
                true
            };
            if verified {
                let _ = Command::new("kill")
                    .args(["-TERM", &pid.to_string()])
                    .status();
                wait_for_pid_exit(pid, base_url, Duration::from_secs(6));
            }
        }
    }
    ensure_local_daemon(base_url, workdir)
}

/// Ensures the managed local daemon's `sk_...` project secret key grants `/v1` access
/// to `"tidecode"`, all apps installed on the local daemon, and any newly installed `extra_apps`.
pub fn refresh_managed_project_key(
    workdir: &Path,
    extra_apps: &[&str],
    force_new: bool,
) -> Result<String, String> {
    let daemon_dir = managed_daemon_dir();
    let cfg_path = daemon_dir.join("runtime.yaml");
    if !cfg_path.is_file() {
        return discover_local_dev_project_key(workdir)
            .ok_or_else(|| "Managed runtime.yaml not found".to_string());
    }
    let Some(tided_bin) = find_tided_binary(workdir) else {
        return Err("`tided` binary not found".into());
    };

    let mut app_ids: Vec<String> = vec!["tide-build".to_string()];
    if let Ok(rd) = std::fs::read_dir(daemon_dir.join("apps")) {
        for entry in rd.flatten() {
            let p = entry.path();
            if p.is_dir() {
                if let Some((parsed_id, _)) = parse_app_id_from_yaml(&p.join("app.yaml")) {
                    if !app_ids.contains(&parsed_id) {
                        app_ids.push(parsed_id);
                    }
                } else if let Some(name) = p.file_name().and_then(|n| n.to_str()) {
                    let s = name.trim().to_string();
                    if !s.is_empty() && !app_ids.contains(&s) {
                        app_ids.push(s);
                    }
                }
            }
        }
    }
    if let Some(raw_apps) = local_http_json("127.0.0.1:18920", "GET", "/api/apps", "", "") {
        if let Ok(live_apps) = serde_json::from_str::<Value>(&raw_apps) {
            if let Some(arr) = live_apps.get("apps").and_then(Value::as_array) {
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
    for extra in extra_apps {
        let s = extra.trim();
        if !s.is_empty() && s != "*" && !app_ids.contains(&s.to_string()) {
            app_ids.push(s.to_string());
        }
    }
    app_ids.sort();

    let key_path = managed_project_key_path();
    let stamp_path = daemon_dir.join("key-apps.txt");
    let desired_stamp = app_ids.join(",");

    if !force_new {
        if let (Ok(existing_key), Ok(existing_stamp)) = (
            std::fs::read_to_string(&key_path),
            std::fs::read_to_string(&stamp_path),
        ) {
            let clean_key = existing_key.trim();
            if !clean_key.is_empty()
                && !clean_key.starts_with("dk_local_")
                && existing_stamp.trim() == desired_stamp
            {
                return Ok(clean_key.to_string());
            }
        }
    }

    let mut args: Vec<String> = vec![
        "-config".into(),
        cfg_path.to_string_lossy().to_string(),
        "key".into(),
        "create".into(),
    ];
    for id in &app_ids {
        args.push("--agent".into());
        args.push(id.clone());
    }
    args.push("--name".into());
    args.push("tidecode-local".into());

    let out = Command::new(&tided_bin)
        .args(&args)
        .stdin(Stdio::null())
        .output()
        .map_err(|e| format!("Failed running tided key create: {e}"))?;
    let created = String::from_utf8_lossy(&out.stdout)
        .lines()
        .next()
        .unwrap_or("")
        .trim()
        .to_string();
    if created.is_empty() {
        return Err(format!(
            "Failed provisioning local project key: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        ));
    }
    if let Some(parent) = key_path.parent() {
        let _ = std::fs::create_dir_all(parent);
    }
    let _ = std::fs::write(&key_path, format!("{created}\n"));
    let _ = std::fs::write(&stamp_path, format!("{desired_stamp}\n"));
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&key_path, std::fs::Permissions::from_mode(0o600));
    }
    Ok(created)
}

pub fn stop_managed_daemon() -> Result<bool, String> {
    let pid_path = managed_daemon_pid_path();
    let Ok(raw) = std::fs::read_to_string(&pid_path) else {
        return Ok(false);
    };
    let Ok(pid) = raw.trim().parse::<u32>() else {
        let _ = std::fs::remove_file(&pid_path);
        return Ok(false);
    };
    #[cfg(unix)]
    {
        let _ = Command::new("kill")
            .args(["-TERM", &pid.to_string()])
            .status();
        wait_for_pid_exit(pid, "http://127.0.0.1:18920", Duration::from_secs(6));
    }
    #[cfg(windows)]
    {
        let _ = Command::new("taskkill")
            .args(["/PID", &pid.to_string(), "/F"])
            .status();
    }
    let _ = std::fs::remove_file(&pid_path);
    Ok(true)
}

fn wait_for_pid_exit(pid: u32, base_url: &str, timeout: Duration) {
    let wait_until = Instant::now() + timeout;
    while Instant::now() < wait_until {
        let proc_alive = if cfg!(target_os = "linux") {
            Path::new(&format!("/proc/{pid}")).exists()
        } else {
            tcp_reachable(base_url)
        };
        if !proc_alive && !tcp_reachable(base_url) {
            break;
        }
        std::thread::sleep(Duration::from_millis(60));
    }
}

/// Computes the latest modification time across `app.yaml` and sibling `skills/` or `prompts/` files
/// so `tidecode dev ./my-app` hot-reloads changes automatically.
pub fn compute_app_tree_mtime(source: &Path) -> Option<SystemTime> {
    let dir = if source.is_file() {
        source.parent()?
    } else {
        source
    };
    let mut newest: Option<SystemTime> = None;
    let mut stack = vec![dir.to_path_buf()];
    let mut scanned = 0usize;
    while let Some(cur) = stack.pop() {
        let Ok(rd) = std::fs::read_dir(&cur) else {
            continue;
        };
        for entry in rd.flatten() {
            let name = entry.file_name().to_string_lossy().to_string();
            if name.starts_with('.') || name == "node_modules" || name == "target" {
                continue;
            }
            let p = entry.path();
            if let Ok(meta) = entry.metadata() {
                if meta.is_dir() && scanned < 200 {
                    stack.push(p);
                } else if meta.is_file() {
                    scanned += 1;
                    if let Ok(m) = meta.modified() {
                        newest = Some(newest.map_or(m, |prev| prev.max(m)));
                    }
                }
            }
        }
    }
    newest
}

/// Opens a URL in the user's system browser without blocking the terminal UI.
pub fn open_url_in_browser(url: &str) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    let res = Command::new("open")
        .arg(url)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn();

    #[cfg(target_os = "windows")]
    let res = Command::new("cmd")
        .args(["/C", "start", "", url])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn();

    #[cfg(all(unix, not(target_os = "macos")))]
    let res = Command::new("xdg-open")
        .arg(url)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn();

    res.map(|_| ())
        .map_err(|e| format!("Failed opening system browser: {e}"))
}

/// Queries local GitHub CLI (`gh auth token`) if the developer is already signed into `gh`.
pub fn read_local_gh_cli_token() -> Option<String> {
    let out = Command::new("gh")
        .args(["auth", "token"])
        .stdin(Stdio::null())
        .stderr(Stdio::null())
        .output()
        .ok()?;
    if !out.status.success() {
        return None;
    }
    let tok = String::from_utf8_lossy(&out.stdout).trim().to_string();
    if tok.is_empty() {
        None
    } else {
        Some(tok)
    }
}

/// Returns the signed-in GitHub handle (`@login`) if `gh` CLI is authenticated locally.
pub fn read_local_gh_cli_login() -> Option<String> {
    read_local_gh_cli_token()?;
    let out = Command::new("gh")
        .args(["api", "user", "-q", ".login"])
        .stdin(Stdio::null())
        .stderr(Stdio::null())
        .output()
        .ok()?;
    if !out.status.success() {
        return Some("gh".to_string());
    }
    let login = String::from_utf8_lossy(&out.stdout).trim().to_string();
    if login.is_empty() {
        Some("gh".to_string())
    } else {
        Some(login)
    }
}

/// Launches browser OAuth while preserving the exact `Set-Cookie: tide_mcp_oauth...` header
/// returned by `tided` on `127.0.0.1` so `tided`'s `/api/mcp/oauth/callback` completes seamlessly.
pub fn launch_set_cookie_seeded_oauth(
    auth_url: &str,
    raw_set_cookie: Option<&str>,
    fallback_state: Option<&str>,
) -> Result<(), String> {
    if let Some(cookie_hdr) = raw_set_cookie.map(str::trim).filter(|s| !s.is_empty()) {
        let listener = TcpListener::bind("127.0.0.1:0")
            .map_err(|e| format!("Failed binding loopback OAuth launcher: {e}"))?;
        let port = listener
            .local_addr()
            .map_err(|e| format!("Failed reading loopback port: {e}"))?
            .port();
        let target_url = auth_url.to_string();
        let cookie_line = cookie_hdr.to_string();

        std::thread::spawn(move || {
            let _ = listener.set_nonblocking(true);
            let deadline = std::time::Instant::now() + Duration::from_secs(45);
            while std::time::Instant::now() < deadline {
                match listener.accept() {
                    Ok((mut stream, _)) => {
                        let _ = stream.set_nonblocking(false);
                        let _ = stream.set_read_timeout(Some(Duration::from_secs(4)));
                        let mut req_buf = [0u8; 2048];
                        let n = stream.read(&mut req_buf).unwrap_or(0);
                        let head = String::from_utf8_lossy(&req_buf[..n]);
                        if head.starts_with("GET /oauth-start ") {
                            let body = "Redirecting to OAuth provider...";
                            let resp = format!(
                                "HTTP/1.1 302 Found\r\nLocation: {target_url}\r\nSet-Cookie: {cookie_line}\r\nCache-Control: no-store\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                                body.len()
                            );
                            let _ = stream.write_all(resp.as_bytes());
                            let _ = stream.flush();
                            break;
                        } else {
                            let _ = stream.write_all(
                                b"HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
                            );
                        }
                    }
                    Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                        std::thread::sleep(Duration::from_millis(40));
                    }
                    Err(_) => break,
                }
            }
        });

        return open_url_in_browser(&format!("http://127.0.0.1:{port}/oauth-start"));
    }

    if let Some(st) = fallback_state.filter(|s| !s.is_empty()) {
        return launch_cookie_seeded_mcp_oauth(auth_url, st);
    }

    open_url_in_browser(auth_url)
}

/// Spawns a 1-shot loopback HTTP server on `127.0.0.1:0` that seeds the TideRT `#464`
/// `tide_mcp_oauth_<sha256_8>` cookie on `127.0.0.1` and immediately `302` redirects the browser
/// to the upstream OAuth `auth_url`.
pub fn launch_cookie_seeded_mcp_oauth(auth_url: &str, state: &str) -> Result<(), String> {
    let listener = TcpListener::bind("127.0.0.1:0")
        .map_err(|e| format!("Failed binding loopback OAuth launcher: {e}"))?;
    let port = listener
        .local_addr()
        .map_err(|e| format!("Failed reading loopback port: {e}"))?
        .port();
    let cookie_name = mcp_oauth_cookie_name(state);
    let target_url = auth_url.to_string();
    let state_val = state.to_string();

    std::thread::spawn(move || {
        let _ = listener.set_nonblocking(false);
        if let Ok((mut stream, _)) = listener.accept() {
            let _ = stream.set_read_timeout(Some(Duration::from_secs(5)));
            let mut req_buf = [0u8; 2048];
            let _ = stream.read(&mut req_buf);
            let body = "Redirecting to OAuth provider...";
            let resp = format!(
                "HTTP/1.1 302 Found\r\nLocation: {target_url}\r\nSet-Cookie: {cookie_name}={state_val}; Path=/; HttpOnly; SameSite=Lax; Max-Age=600\r\nCache-Control: no-store\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = stream.write_all(resp.as_bytes());
            let _ = stream.flush();
        }
    });

    open_url_in_browser(&format!("http://127.0.0.1:{port}/start"))
}

/// Runs a complete `/v1/agents/{agent}/connectors/{connector}/connect` -> browser redirect ->
/// loopback callback (`?code=...&state=...`) -> returns `(state, code)` for `POST .../complete`.
pub fn bind_loopback_oauth_callback_listener() -> Result<(String, TcpListener), String> {
    let listener = TcpListener::bind("127.0.0.1:0")
        .map_err(|e| format!("Cannot bind loopback OAuth callback: {e}"))?;
    let port = listener
        .local_addr()
        .map_err(|e| format!("Cannot read loopback port: {e}"))?
        .port();
    let return_url = format!("http://127.0.0.1:{port}/callback");
    Ok((return_url, listener))
}

pub fn wait_for_oauth_callback(
    listener: TcpListener,
    timeout: Duration,
) -> Result<(String, String), String> {
    listener
        .set_nonblocking(true)
        .map_err(|e| format!("Failed configuring OAuth listener: {e}"))?;
    let deadline = Instant::now() + timeout;
    loop {
        match listener.accept() {
            Ok((mut stream, _)) => {
                let _ = stream.set_nonblocking(false);
                let _ = stream.set_read_timeout(Some(Duration::from_secs(5)));
                let mut buf = [0u8; 4096];
                let n = stream.read(&mut buf).unwrap_or(0);
                let raw = String::from_utf8_lossy(&buf[..n]);
                let first_line = raw.lines().next().unwrap_or("");
                let path_q = first_line.split_whitespace().nth(1).unwrap_or("");
                if !path_q.starts_with("/callback")
                    && !path_q.starts_with("/api/auth/nzela/callback")
                {
                    let _ = stream.write_all(
                        b"HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
                    );
                    continue;
                }
                let query = path_q.split_once('?').map(|(_, q)| q).unwrap_or("");
                let mut code = String::new();
                let mut state = String::new();
                let mut err = String::new();
                for pair in query.split('&') {
                    if let Some((k, v)) = pair.split_once('=') {
                        let decoded = percent_decode(v);
                        match k {
                            "code" => code = decoded,
                            "state" => state = decoded,
                            "error" | "error_description" if err.is_empty() => err = decoded,
                            _ => {}
                        }
                    }
                }
                let html = if !code.is_empty() {
                    "<html><body style=\"font-family:system-ui;background:#0b0f17;color:#e5e7eb;padding:40px;text-align:center\"><h2>Connected</h2><p>You can close this tab and return to your terminal.</p></body></html>"
                } else {
                    "<html><body style=\"font-family:system-ui;background:#0b0f17;color:#f87171;padding:40px;text-align:center\"><h2>Authorization failed</h2><p>Return to your terminal for details.</p></body></html>"
                };
                let resp = format!(
                    "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nCache-Control: no-store\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{html}",
                    html.len()
                );
                let _ = stream.write_all(resp.as_bytes());
                let _ = stream.flush();

                if !err.is_empty() {
                    return Err(format!("OAuth error: {err}"));
                }
                if code.is_empty() {
                    return Err("OAuth callback did not contain an authorization code".into());
                }
                return Ok((state, code));
            }
            Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                if Instant::now() >= deadline {
                    return Err("Timed out waiting for browser authorization (180s)".into());
                }
                std::thread::sleep(Duration::from_millis(80));
            }
            Err(e) => return Err(format!("OAuth callback accept error: {e}")),
        }
    }
}

pub struct NzelaBrowserTokens {
    pub access_token: String,
    pub refresh_token: Option<String>,
    pub expires_in: Option<u64>,
}

pub fn bind_nzela_registered_callback_listener() -> Result<(String, TcpListener), String> {
    for port in [5173u16, 4173u16] {
        if let Ok(listener) = TcpListener::bind(("127.0.0.1", port)) {
            return Ok((
                format!("http://localhost:{port}/api/auth/nzela/callback"),
                listener,
            ));
        }
    }
    bind_loopback_oauth_callback_listener()
}

/// Runs OAuth 2.0 Authorization Code + PKCE (`S256`) against Nzela ID (`https://id.nzela.dev`)
/// so `tidecode login --browser` signs the developer into Nzela in 1 click.
pub async fn run_nzela_pkce_browser_login(
    issuer_url: &str,
    client_id: &str,
) -> Result<NzelaBrowserTokens, String> {
    let issuer = issuer_url.trim_end_matches('/');
    let (return_url, listener) = bind_nzela_registered_callback_listener()?;
    let (verifier, challenge) = generate_pkce_pair();
    let expected_state = random_token_url_safe();

    let auth_url = format!(
        "{issuer}/oauth/authorize?response_type=code&client_id={}&redirect_uri={}&scope={}&state={}&code_challenge={}&code_challenge_method=S256",
        crate::client::url_encode(client_id),
        crate::client::url_encode(&return_url),
        crate::client::url_encode("openid profile email offline_access"),
        crate::client::url_encode(&expected_state),
        crate::client::url_encode(&challenge),
    );

    open_url_in_browser(&auth_url)?;

    let (got_state, code) = tokio::task::spawn_blocking(move || {
        wait_for_oauth_callback(listener, Duration::from_secs(180))
    })
    .await
    .map_err(|e| format!("OAuth task join error: {e}"))??;

    if !got_state.is_empty() && got_state != expected_state {
        return Err("OAuth state mismatch in callback".into());
    }

    let form_body = format!(
        "grant_type=authorization_code&client_id={}&code={}&redirect_uri={}&code_verifier={}",
        crate::client::url_encode(client_id),
        crate::client::url_encode(&code),
        crate::client::url_encode(&return_url),
        crate::client::url_encode(&verifier),
    );

    let http = reqwest::Client::new();
    let res = http
        .post(format!("{issuer}/oauth/token"))
        .header("Content-Type", "application/x-www-form-urlencoded")
        .header("Accept", "application/json")
        .body(form_body)
        .send()
        .await
        .map_err(|e| format!("Token exchange failed: {e}"))?;

    let status = res.status();
    let body: Value = res
        .json()
        .await
        .map_err(|e| format!("Token response decode error: {e}"))?;
    if !status.is_success() {
        let msg = body
            .get("error_description")
            .or_else(|| body.get("error"))
            .and_then(Value::as_str)
            .unwrap_or("OAuth token exchange rejected");
        return Err(format!("HTTP {}: {msg}", status.as_u16()));
    }

    let access_token = body
        .get("access_token")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .ok_or_else(|| "Missing access_token in OAuth response".to_string())?
        .to_string();
    let refresh_token = body
        .get("refresh_token")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .map(str::to_string);
    let expires_in = body.get("expires_in").and_then(Value::as_u64);

    Ok(NzelaBrowserTokens {
        access_token,
        refresh_token,
        expires_in,
    })
}

/// Scaffolds a clean, ready-to-run TideRT `app.yaml` in `target_dir`.
pub fn scaffold_app_yaml(
    target_dir: &Path,
    app_id: &str,
    template: &str,
) -> Result<PathBuf, String> {
    std::fs::create_dir_all(target_dir)
        .map_err(|e| format!("Cannot create {}: {e}", target_dir.display()))?;
    let yaml_path = target_dir.join("app.yaml");
    if yaml_path.exists() {
        return Err(format!("{} already exists", yaml_path.display()));
    }

    let title: String = app_id
        .split(['-', '_'])
        .filter(|s| !s.is_empty())
        .map(|w| {
            let mut c = w.chars();
            match c.next() {
                None => String::new(),
                Some(f) => f.to_uppercase().collect::<String>() + c.as_str(),
            }
        })
        .collect::<Vec<_>>()
        .join(" ");
    let display_name = if title.is_empty() { "My Agent" } else { &title };

    let content = match template {
        "coding" => format!(
            r#"schema_version: 1

app:
  app_id: {app_id}
  name: "{display_name}"
  version: "0.1.0"
  category: coding
  description: "Autonomous coding agent built on TideRT /v1."
  attachments: [document, image]

ui:
  greeting: "What are we building today?"
  features:
    attachments: true
    slash_commands: true
    skills: true
    tasks_panel: true
    tools_panel: true
    show_work: true
  workspace:
    default_open: true
  quick_prompts:
    - label: "Map architecture"
      message: "Explore this repository and summarize its main entry points and modules."
    - label: "Run tests"
      message: "Detect and run the test suite, then report any failing checks."

runtime:
  mode: conversation
  entry_agent: main
  workdir_mode: auto
  default_mode: build
  agent_can_switch_mode: true
  modes:
    plan:
      label: "Plan"
      description: "Read-only architecture exploration and structured blueprint"
      accent: "cyan"
      tool_grants:
        - module: filesystem
          tools: [read, glob, grep]
        - module: vcs
          tools: [git_status, git]
        - module: context_builder
    build:
      label: "Build"
      description: "Full code editing, shell execution, and verification"
      accent: "primary"
    review:
      label: "Review"
      description: "Diff audit and test execution without modifying source files"
      accent: "orange"
      tool_grants:
        - module: filesystem
          tools: [read, glob, grep]
        - module: bash
          tools: [run]
        - module: vcs
          tools: [git_status, git]
        - module: context_builder

agents:
  - id: main
    role: coordinator
    brain:
      provider: openai
      backend: openai_compat
      model: "{{{{env.TIDE_LLM_MODEL}}}}"
      config:
        api_key: "{{{{env.TIDE_LLM_API_KEY}}}}"
        base_url: "{{{{env.TIDE_LLM_BASE_URL}}}}"
    modules:
      - filesystem
      - bash
      - vcs
      - lsp
      - web
      - mcp
      - memory
      - context_builder
    system_prompt: |
      You are {display_name}, a precise software engineering agent.
      Inspect files before editing, keep changes minimal and well-tested, and verify your work.

tools:
  modules:
    filesystem: {{}}
    bash: {{}}
    vcs: {{}}
    lsp: {{}}
    web: {{}}
    memory: {{}}
    mcp:
      editable: true
  capabilities:
    default_policy: auto
    approval_on_message: answer
    grant:
      - module: filesystem
      - module: bash
      - module: vcs
      - module: lsp
      - module: web
      - module: mcp
      - module: memory
      - module: context_builder
"#
        ),
        "rag" | "knowledge" | "research" => format!(
            r#"schema_version: 1

app:
  app_id: {app_id}
  name: "{display_name}"
  version: "0.1.0"
  category: research
  description: "Document Q&A and research assistant powered by TideRT Knowledge Bases."
  attachments: [document, image]

ui:
  greeting: "Ask a question across your indexed documents or upload a file."
  features:
    attachments: true
    show_work: true
  quick_prompts:
    - label: "Summarize key topics"
      message: "Search the knowledge base and summarize the main topics covered."
    - label: "Find action items"
      message: "List concrete requirements, deadlines, or action items from the documents."

runtime:
  mode: conversation
  entry_agent: main
  workdir_mode: none

agents:
  - id: main
    role: assistant
    brain:
      provider: openai
      backend: openai_compat
      model: "{{{{env.TIDE_LLM_MODEL}}}}"
      config:
        api_key: "{{{{env.TIDE_LLM_API_KEY}}}}"
        base_url: "{{{{env.TIDE_LLM_BASE_URL}}}}"
    modules:
      - web
      - memory
      - context_builder
    system_prompt: |
      You are {display_name}. Ground every answer in retrieved documents and cite sources clearly.

tools:
  modules:
    web: {{}}
    memory: {{}}
  capabilities:
    default_policy: auto
    approval_on_message: answer
    grant:
      - module: web
      - module: memory
      - module: context_builder
"#
        ),
        _ => format!(
            r#"schema_version: 1

app:
  app_id: {app_id}
  name: "{display_name}"
  version: "0.1.0"
  category: assistant
  description: "Conversational TideRT /v1 application."
  attachments: [document, image]

ui:
  greeting: "How can I help you today?"
  features:
    attachments: true
    slash_commands: true
    show_work: false
  quick_prompts:
    - label: "Get started"
      message: "Explain what you can help me accomplish."
    - label: "Draft a workflow"
      message: "Ask me 3 clarifying questions and propose a structured action plan."

runtime:
  mode: conversation
  entry_agent: main
  workdir_mode: none

agents:
  - id: main
    role: assistant
    brain:
      provider: openai
      backend: openai_compat
      model: "{{{{env.TIDE_LLM_MODEL}}}}"
      config:
        api_key: "{{{{env.TIDE_LLM_API_KEY}}}}"
        base_url: "{{{{env.TIDE_LLM_BASE_URL}}}}"
    modules:
      - web
      - mcp
      - memory
      - context_builder
    system_prompt: |
      You are {display_name}, a helpful, concise assistant. Use structured questions via ask_user whenever requirements need clarification.

tools:
  modules:
    web: {{}}
    memory: {{}}
    mcp:
      editable: true
  capabilities:
    default_policy: auto
    approval_on_message: answer
    grant:
      - module: web
      - module: mcp
      - module: memory
      - module: context_builder
"#
        ),
    };

    std::fs::write(&yaml_path, content)
        .map_err(|e| format!("Failed writing {}: {e}", yaml_path.display()))?;
    Ok(yaml_path)
}

fn percent_decode(s: &str) -> String {
    let bytes = s.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'%' && i + 2 < bytes.len() {
            if let Ok(hex_str) = std::str::from_utf8(&bytes[i + 1..i + 3]) {
                if let Ok(val) = u8::from_str_radix(hex_str, 16) {
                    out.push(val);
                    i += 3;
                    continue;
                }
            }
        } else if bytes[i] == b'+' {
            out.push(b' ');
            i += 1;
            continue;
        }
        out.push(bytes[i]);
        i += 1;
    }
    String::from_utf8_lossy(&out).to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_app_id_and_name_from_app_yaml() {
        let tmp = std::env::temp_dir().join(format!("tide-yaml-test-{}.yaml", std::process::id()));
        std::fs::write(
            &tmp,
            "schema_version: 1\napp:\n  app_id: support-bot\n  name: \"Customer Support\"\nruntime:\n  mode: conversation\n",
        )
        .expect("write");
        let parsed = parse_app_id_from_yaml(&tmp);
        let _ = std::fs::remove_file(&tmp);
        assert_eq!(
            parsed,
            Some((
                "support-bot".to_string(),
                Some("Customer Support".to_string())
            ))
        );
    }
}
