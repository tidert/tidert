mod bundled_agent;
mod client;
mod commands;
mod config;
mod crypto;
mod daemon;
mod devstack;
mod docs;
mod input;
mod markdown;
mod mcp_catalog;
mod os_tools;
mod protocol;
mod stack;
mod state;
mod terminal_guard;
mod tui;

use std::io::{IsTerminal, Read, Write};
use std::path::{Path, PathBuf};

use clap::Parser;
use serde_json::json;
use tokio::sync::mpsc;

use crate::bundled_agent::{
    discover_local_app_dir_by_slug, ensure_embedded_default_agent_bundle, EMBEDDED_TIDECODE_VERSION,
};
use crate::client::{
    ApprovalDecisionPayload, CreateConversationParams, PostMessageParams, TideHttpClient,
};
use crate::commands::{execute_cli_subcommand, CliCommand};
use crate::config::{
    active_gateway_url_for_runtime, cli_version, discover_daemon_base_url,
    discover_local_dev_project_key_for_url, explicit_url_configured, is_loopback_url,
    is_tide_dev_runtime_url, load_stored_auth, normalize_base_url, pick_gateway_model,
    save_stored_auth, strip_v1_suffix, tcp_reachable, try_mint_local_dev_token, ResolvedConfig,
    StoredAuthConfig, DEFAULT_AGENT_ID, DEFAULT_BASE_URL,
};
use crate::daemon::{
    ensure_local_daemon, find_tided_binary, parse_app_id_from_yaml, refresh_managed_project_key,
    resolve_app_yaml_target,
};
use crate::devstack::{refresh_devstack_project_key, DevPaths};
use crate::protocol::TideSseEnvelope;
use crate::state::{format_tool_call_label, is_hidden_todo_tool, sanitize_provider_error};

#[derive(Debug, Parser)]
#[command(
    name = "tide",
    version = cli_version(),
    about = "Official TideRT CLI (`tide dev`), interactive agent builder (`tide build`), and universal agent launcher (`tide chat <agent>`)"
)]
struct CliArgs {
    #[command(subcommand)]
    command: Option<CliCommand>,

    /// Path to an app.yaml file or folder to install/reload and launch immediately
    #[arg(long = "app", global = true)]
    app_path: Option<PathBuf>,

    /// Non-interactive print mode: stream answer to stdout and exit (supports piped stdin)
    #[arg(short = 'p', long = "print", global = true)]
    print_mode: bool,

    /// Emit raw TideRT /v1 SSE events as newline-delimited JSON in --print mode
    #[arg(long = "json", global = true)]
    json_output: bool,

    /// Auto-approve tool calls when running in non-interactive --print mode
    #[arg(long = "yes", short = 'y', global = true)]
    auto_approve: bool,

    /// Attach one or more local files/images via POST /v1/files
    #[arg(short = 'a', long = "attach", global = true)]
    attachments: Vec<PathBuf>,

    /// Resume the most recent conversation for this agent
    #[arg(short = 'c', long = "continue", global = true)]
    continue_latest: bool,

    /// Resume a specific conversation ID
    #[arg(short = 's', long = "session", global = true)]
    session: Option<String>,

    /// Target workspace repository path (defaults to current working directory)
    #[arg(short = 'w', long = "workdir", global = true)]
    workdir: Option<PathBuf>,

    /// LLM model identifier
    #[arg(short = 'm', long = "model", env = "TIDE_LLM_MODEL", global = true)]
    model: Option<String>,

    /// Initial agent mode (e.g. plan, build, review)
    #[arg(long = "mode", global = true)]
    mode: Option<String>,

    /// TideRT /v1 agent ID
    #[arg(long = "agent", env = "TIDE_AGENT")]
    agent: Option<String>,

    /// TideRT /v1 base URL (e.g. http://127.0.0.1:18920/v1)
    #[arg(long = "url", env = "TIDE_API_URL")]
    url: Option<String>,

    /// Bearer token (`eut_...` user token or `dk_...` project key)
    #[arg(long = "token", env = "TIDE_API_TOKEN")]
    token: Option<String>,

    /// Optional app.yaml path or initial prompt words
    #[arg(trailing_var_arg = true)]
    prompt: Vec<String>,
}

#[tokio::main]
async fn main() {
    let mut args = CliArgs::parse();

    // Unpack `chat`/`run` and `dev` subcommands into unified launch parameters
    let mut dev_mode_source: Option<PathBuf> = None;
    let mut positional_target_or_prompt = args.prompt.clone();
    let mut explicit_launch_subcmd = false;

    match args.command.take() {
        Some(CliCommand::Build { mut prompt }) => {
            explicit_launch_subcmd = true;
            positional_target_or_prompt.clear();
            args.agent = Some(DEFAULT_AGENT_ID.to_string());
            if args.workdir.is_none() {
                if let Some(first) = prompt.first() {
                    let candidate = Path::new(first);
                    if candidate.is_dir() {
                        args.workdir = Some(PathBuf::from(prompt.remove(0)));
                    } else if let Some((dir, _)) = resolve_app_yaml_target(candidate) {
                        prompt.remove(0);
                        args.workdir = Some(dir);
                    }
                }
            }
            positional_target_or_prompt.extend(prompt);
        }
        Some(CliCommand::Chat { target, prompt }) => {
            explicit_launch_subcmd = true;
            positional_target_or_prompt.clear();
            let lookup_wd = args
                .workdir
                .clone()
                .or_else(|| std::env::current_dir().ok())
                .unwrap_or_else(|| PathBuf::from("."));
            if let Some(t) = target {
                if t == "build" || t == DEFAULT_AGENT_ID {
                    args.agent = Some(DEFAULT_AGENT_ID.to_string());
                } else if resolve_app_yaml_target(Path::new(&t)).is_some() {
                    args.app_path = Some(PathBuf::from(t));
                } else if let Some((found_dir, _)) = discover_local_app_dir_by_slug(&t, &lookup_wd)
                {
                    args.app_path = Some(found_dir);
                } else if args.agent.is_none()
                    && looks_like_agent_slug(&t)
                    && (!prompt.is_empty() || !t.contains(' '))
                {
                    args.agent = Some(t);
                } else {
                    positional_target_or_prompt.push(t);
                }
            }
            positional_target_or_prompt.extend(prompt);
        }
        Some(CliCommand::Watch { path }) => {
            explicit_launch_subcmd = true;
            args.app_path = Some(path.clone());
            dev_mode_source = Some(path);
        }
        Some(CliCommand::Docs {
            query,
            search,
            outline,
            full,
            limit,
        }) => {
            if let Err(err) =
                commands::execute_docs_subcommand(&query, search.as_deref(), outline, full, limit)
            {
                eprintln!("error: {err}");
                std::process::exit(1);
            }
            return;
        }
        Some(mut other_subcmd) => {
            if let CliCommand::Apply { yes, .. } = &mut other_subcmd {
                *yes = args.auto_approve;
            }
            let cfg = resolve_runtime_config(&args, None).await;
            if let Err(err) = execute_cli_subcommand(other_subcmd, &cfg).await {
                eprintln!("error: {err}");
                std::process::exit(1);
            }
            return;
        }
        None => {
            // Check if the first bare argument is a local `app.yaml` file or directory containing `app.yaml`!
            if args.app_path.is_none() {
                if let Some(first) = positional_target_or_prompt.first() {
                    if resolve_app_yaml_target(Path::new(first)).is_some() {
                        let p = PathBuf::from(positional_target_or_prompt.remove(0));
                        args.app_path = Some(p);
                    }
                }
            }
        }
    }

    let stdin_is_tty = std::io::stdin().is_terminal();
    let stdout_is_tty = std::io::stdout().is_terminal();
    let mut pre_read_piped_stdin: Option<String> = None;

    if !explicit_launch_subcmd
        && !args.print_mode
        && args.app_path.is_none()
        && !positional_target_or_prompt.is_empty()
    {
        let piped = if !stdin_is_tty {
            read_piped_stdin_if_ready(25)
        } else {
            String::new()
        };
        if piped.trim().is_empty() {
            eprintln!(
                "error: unknown subcommand `{}` (run `tide --help` to list commands, or use `tide build \"...\"` / `tide -p \"...\"` for prompts)",
                positional_target_or_prompt[0]
            );
            std::process::exit(2);
        }
        pre_read_piped_stdin = Some(piped);
    }

    let cfg = match prepare_launch_config(&args, dev_mode_source).await {
        Ok(c) => c,
        Err(err) => {
            eprintln!("error: {err}");
            std::process::exit(1);
        }
    };

    let joined_prompt = {
        let p = positional_target_or_prompt.join(" ").trim().to_string();
        if p.is_empty() {
            None
        } else {
            Some(p)
        }
    };

    if args.print_mode || !stdout_is_tty {
        let mut full_prompt = joined_prompt.unwrap_or_default();
        if !stdin_is_tty {
            let wait_ms = if full_prompt.trim().is_empty() {
                1500
            } else {
                30
            };
            let piped = match pre_read_piped_stdin {
                Some(buf) => buf,
                None => read_piped_stdin_if_ready(wait_ms),
            };
            if !piped.trim().is_empty() {
                if full_prompt.is_empty() {
                    full_prompt = piped;
                } else {
                    full_prompt = format!("{full_prompt}\n\n```\n{}\n```", piped.trim_end());
                }
            }
        }
        if full_prompt.trim().is_empty() && args.attachments.is_empty() {
            eprintln!("error: provide a prompt (e.g. `tide -p \"explain Cargo.toml\"`)");
            std::process::exit(2);
        }
        if let Err(err) = run_print_mode(
            cfg,
            full_prompt,
            args.attachments,
            args.session,
            args.continue_latest,
            args.json_output,
            args.auto_approve,
        )
        .await
        {
            eprintln!("error: {err}");
            std::process::exit(1);
        }
        return;
    }

    if let Err(err) = tui::run_interactive_tui(
        cfg,
        joined_prompt,
        args.attachments,
        args.session,
        args.continue_latest,
    )
    .await
    {
        terminal_guard::restore_tty_sync();
        eprintln!("error: {err}");
        std::process::exit(1);
    }
}

#[cfg(unix)]
fn stdin_has_ready_bytes(timeout_ms: i32) -> bool {
    #[repr(C)]
    struct PollFd {
        fd: i32,
        events: i16,
        revents: i16,
    }
    extern "C" {
        fn poll(fds: *mut PollFd, nfds: usize, timeout: i32) -> i32;
    }
    const POLLIN: i16 = 0x0001;
    let mut pfd = PollFd {
        fd: 0,
        events: POLLIN,
        revents: 0,
    };
    let rc = unsafe { poll(&mut pfd as *mut PollFd, 1, timeout_ms) };
    rc > 0
}

#[cfg(not(unix))]
fn stdin_has_ready_bytes(_timeout_ms: i32) -> bool {
    true
}

fn read_piped_stdin_if_ready(timeout_ms: i32) -> String {
    if !stdin_has_ready_bytes(timeout_ms) {
        return String::new();
    }
    let mut buf = String::new();
    let _ = std::io::stdin().read_to_string(&mut buf);
    buf
}

fn looks_like_agent_slug(s: &str) -> bool {
    !s.is_empty()
        && s.len() <= 64
        && s.chars()
            .all(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_')
}

async fn prepare_launch_config(
    args: &CliArgs,
    dev_watch: Option<PathBuf>,
) -> Result<ResolvedConfig, String> {
    let mut cfg = resolve_runtime_config(args, dev_watch.clone()).await;

    // If an auto-discovered local daemon (e.g. an older `tide dev` started without `public_api: enabled: true`)
    // does not serve `/v1` (`public_api`), fall back cleanly to the `/v1`-enabled managed daemon (`18920`)!
    if !explicit_url_configured(args.url.as_deref())
        && is_loopback_url(&cfg.base_url)
        && cfg.base_url != DEFAULT_BASE_URL
        && tcp_reachable(&cfg.base_url)
        && cfg.token.is_none()
    {
        let fallback_args = CliArgs {
            command: None,
            app_path: args.app_path.clone(),
            print_mode: args.print_mode,
            json_output: args.json_output,
            auto_approve: args.auto_approve,
            attachments: args.attachments.clone(),
            continue_latest: args.continue_latest,
            session: args.session.clone(),
            workdir: args.workdir.clone(),
            model: args.model.clone(),
            mode: args.mode.clone(),
            agent: args.agent.clone(),
            url: Some(DEFAULT_BASE_URL.to_string()),
            token: args.token.clone(),
            prompt: args.prompt.clone(),
        };
        cfg = resolve_runtime_config(&fallback_args, dev_watch).await;
    }

    // If launching an explicit `app.yaml` / folder (or if local daemon isn't running yet),
    // ensure local daemon is up and install/reload the target `app.yaml` seamlessly!
    if let Some(ref raw_app_path) = args.app_path {
        let Some((app_dir, yaml_file)) = resolve_app_yaml_target(raw_app_path) else {
            return Err(format!("No `app.yaml` found at {}", raw_app_path.display()));
        };
        if let Ok(Some(pk)) = ensure_local_daemon(&cfg.base_url, Path::new(&cfg.workdir)) {
            if cfg.project_secret_key.is_none() {
                cfg.project_secret_key = Some(pk);
            }
        }
        refresh_local_token_if_needed(&mut cfg);

        let client = TideHttpClient::new_with_secret(
            cfg.base_url.clone(),
            cfg.token.clone(),
            cfg.project_secret_key.clone(),
        )?;
        let source_str = app_dir.to_string_lossy().to_string();
        match client.install_daemon_app(&source_str).await {
            Ok(installed) => {
                if !installed.app_id.is_empty() {
                    if let Some(new_pk) = refresh_local_runtime_project_key(
                        &cfg.base_url,
                        Path::new(&cfg.workdir),
                        &[&installed.app_id],
                    ) {
                        cfg.project_secret_key = Some(new_pk);
                        cfg.token = None;
                        refresh_local_token_if_needed(&mut cfg);
                    }
                    cfg.agent = installed.app_id;
                }
            }
            Err(install_err) => {
                if let Some((parsed_id, _)) = parse_app_id_from_yaml(&yaml_file) {
                    match client.reload_daemon_app(&parsed_id).await {
                        Ok(reloaded) => {
                            cfg.agent = if reloaded.app_id.is_empty() {
                                parsed_id
                            } else {
                                reloaded.app_id
                            };
                        }
                        Err(_) => {
                            return Err(format!(
                                "Failed installing {} on {}: {install_err}",
                                yaml_file.display(),
                                cfg.daemon_root_url
                            ));
                        }
                    }
                } else {
                    return Err(format!(
                        "Failed installing {}: {install_err}",
                        yaml_file.display()
                    ));
                }
            }
        }
        if cfg.watched_app_source.is_some() {
            cfg.watched_app_source = Some(app_dir);
        }
    } else {
        if is_loopback_url(&cfg.base_url) {
            if !tcp_reachable(&cfg.base_url) {
                // Auto-start local daemon with embedded pre-installed coding & agent-builder bundle!
                if let Ok(Some(pk)) = ensure_local_daemon(&cfg.base_url, Path::new(&cfg.workdir)) {
                    if cfg.project_secret_key.is_none() {
                        cfg.project_secret_key = Some(pk);
                    }
                    refresh_local_token_if_needed(&mut cfg);
                }
            }
            // Ensure local project key covers all installed daemon apps (both standalone managed daemon and `tide dev` stack!)
            if let Some(new_pk) =
                refresh_local_runtime_project_key(&cfg.base_url, Path::new(&cfg.workdir), &[])
            {
                if cfg.project_secret_key.as_deref() != Some(new_pk.as_str()) {
                    cfg.project_secret_key = Some(new_pk);
                }
            }
            if cfg.token.is_none() || cfg.agent != DEFAULT_AGENT_ID {
                let needs_remint = if let Some(ref existing_tok) = cfg.token {
                    match TideHttpClient::new(cfg.base_url.clone(), Some(existing_tok.clone())) {
                        Ok(probe) => probe
                            .list_agents()
                            .await
                            .map(|list| !list.iter().any(|a| a.id == cfg.agent))
                            .unwrap_or(true),
                        Err(_) => true,
                    }
                } else {
                    true
                };
                if needs_remint {
                    if let Some(pk) = refresh_local_runtime_project_key(
                        &cfg.base_url,
                        Path::new(&cfg.workdir),
                        &[],
                    ) {
                        cfg.project_secret_key = Some(pk);
                    }
                    cfg.token = None;
                    refresh_local_token_if_needed(&mut cfg);
                }
            }

            if let Ok(client) = TideHttpClient::new_with_secret(
                cfg.base_url.clone(),
                cfg.token.clone(),
                cfg.project_secret_key.clone(),
            ) {
                if cfg.agent == DEFAULT_AGENT_ID {
                    // Ensure the embedded pre-installed coding + TideRT agent-builder bundle is installed and up to date
                    if let Ok(bundle_dir) = ensure_embedded_default_agent_bundle() {
                        let needs_install = match client.list_daemon_apps(true).await {
                            Ok(apps) => !apps.iter().any(|a| {
                                a.app_id == DEFAULT_AGENT_ID
                                    && a.version == EMBEDDED_TIDECODE_VERSION
                            }),
                            Err(_) => false,
                        };
                        if needs_install {
                            let _ = client
                                .install_daemon_app(&bundle_dir.to_string_lossy())
                                .await;
                            if let Some(pk) = refresh_local_runtime_project_key(
                                &cfg.base_url,
                                Path::new(&cfg.workdir),
                                &[DEFAULT_AGENT_ID],
                            ) {
                                cfg.project_secret_key = Some(pk);
                                cfg.token = None;
                                refresh_local_token_if_needed(&mut cfg);
                            }
                        }
                    }
                } else if let Ok(agents) = client.list_agents().await {
                    if !agents.iter().any(|a| a.id == cfg.agent) {
                        let available: Vec<&str> = agents.iter().map(|a| a.id.as_str()).collect();
                        let avail_str = if available.is_empty() {
                            "none".to_string()
                        } else {
                            available.join(", ")
                        };
                        return Err(format!(
                            "Agent `{}` is not installed on {} (available: {avail_str}).\nCreate it interactively by running `tide build` and describing your agent, or scaffold one with `tide init {}`.",
                            cfg.agent, cfg.base_url, cfg.agent
                        ));
                    }
                }
            }
        }
    }

    Ok(cfg)
}

fn refresh_local_runtime_project_key(
    base_url: &str,
    workdir: &Path,
    extra_apps: &[&str],
) -> Option<String> {
    if is_tide_dev_runtime_url(base_url) {
        let root = DevPaths::default_root().ok()?;
        let tided_bin = find_tided_binary(workdir)?;
        let dev_paths = DevPaths::at(root);
        let rt_port = crate::config::extract_socket_addr(base_url)
            .and_then(|a| a.rsplit(':').next()?.parse::<u16>().ok())
            .unwrap_or(8000);
        return refresh_devstack_project_key(&dev_paths, &tided_bin, rt_port, extra_apps).ok();
    }
    refresh_managed_project_key(workdir, extra_apps, false).ok()
}

fn refresh_local_token_if_needed(cfg: &mut ResolvedConfig) {
    if cfg.token.is_none() {
        if let Some((minted, label, uid)) =
            try_mint_local_dev_token(&cfg.base_url, Path::new(&cfg.workdir))
        {
            cfg.token = Some(minted.clone());
            cfg.user_label = Some(label.clone());
            cfg.user_id = Some(uid.clone());
            let mut stored = load_stored_auth();
            stored.base_url = Some(cfg.base_url.clone());
            stored.token = Some(minted);
            stored.user_name = Some(label);
            stored.user_id = Some(uid);
            let _ = save_stored_auth(&stored);
        }
    }
}

async fn resolve_runtime_config(
    args: &CliArgs,
    watched_app_source: Option<PathBuf>,
) -> ResolvedConfig {
    let stored = load_stored_auth();

    let workdir_path = args
        .workdir
        .clone()
        .or_else(|| std::env::current_dir().ok())
        .unwrap_or_else(|| PathBuf::from("."));
    let canonical_workdir = std::fs::canonicalize(&workdir_path)
        .unwrap_or(workdir_path)
        .to_string_lossy()
        .to_string();

    let base_url = match args.url.as_deref() {
        Some(u) if !u.trim().is_empty() => normalize_base_url(u),
        _ => discover_daemon_base_url(stored.base_url.as_deref()),
    };
    let daemon_root_url = strip_v1_suffix(&base_url);
    let mut project_secret_key =
        discover_local_dev_project_key_for_url(&base_url, Path::new(&canonical_workdir));
    if project_secret_key.is_none() && is_loopback_url(&base_url) && tcp_reachable(&base_url) {
        project_secret_key =
            refresh_local_runtime_project_key(&base_url, Path::new(&canonical_workdir), &[]);
    }

    let cli_or_env_token = args
        .token
        .clone()
        .or_else(|| std::env::var("TIDE_TOKEN").ok())
        .filter(|s| !s.trim().is_empty());

    let stored_matches_url = stored
        .base_url
        .as_deref()
        .map(normalize_base_url)
        .is_none_or(|u| u == base_url);

    let mut candidate_stored_token = if cli_or_env_token.is_none() && stored_matches_url {
        stored.token.clone()
    } else {
        None
    };

    // Auto-heal stale loopback tokens if a local daemon restarted with a new DB or `auth.enabled: false`
    if let Some(ref tok) = candidate_stored_token {
        if is_loopback_url(&base_url) && tcp_reachable(&base_url) {
            if let Ok(probe) = TideHttpClient::new(base_url.clone(), Some(tok.clone())) {
                if let Err(err) = probe.get_me().await {
                    if err.contains("401") {
                        candidate_stored_token = None;
                    }
                }
            }
        }
    }

    let explicit_token = cli_or_env_token.or(candidate_stored_token);

    let (token, user_label, user_id) = match explicit_token {
        Some(tok) => (
            Some(tok),
            stored.user_name.or(stored.user_handle),
            stored.user_id,
        ),
        None => match try_mint_local_dev_token(&base_url, Path::new(&canonical_workdir)) {
            Some((minted_tok, label, uid)) => {
                let cached = StoredAuthConfig {
                    base_url: Some(base_url.clone()),
                    token: Some(minted_tok.clone()),
                    agent: stored.agent.clone(),
                    model: stored.model.clone(),
                    user_id: Some(uid.clone()),
                    user_handle: None,
                    user_name: Some(label.clone()),
                    user_email: stored.user_email.clone(),
                };
                let _ = save_stored_auth(&cached);
                (Some(minted_tok), Some(label), Some(uid))
            }
            None => (None, None, stored.user_id),
        },
    };

    let inferred_yaml_agent = args
        .app_path
        .as_deref()
        .and_then(resolve_app_yaml_target)
        .and_then(|(_, y)| parse_app_id_from_yaml(&y))
        .map(|(id, _)| id);

    let agent = args
        .agent
        .clone()
        .or(inferred_yaml_agent)
        .unwrap_or_else(|| DEFAULT_AGENT_ID.to_string());

    let model = match args.model.clone().filter(|m| !m.trim().is_empty()) {
        Some(m) => Some(m),
        None if is_tide_dev_runtime_url(&base_url) => {
            let listed = match TideHttpClient::new(base_url.clone(), None) {
                Ok(c) => {
                    c.fetch_gateway_models(&active_gateway_url_for_runtime(&base_url))
                        .await
                }
                Err(_) => Vec::new(),
            };
            pick_gateway_model(&listed, stored.model.as_deref())
        }
        None => stored.model,
    };

    ResolvedConfig {
        base_url,
        daemon_root_url,
        token,
        project_secret_key,
        agent,
        model,
        mode: args.mode.clone(),
        workdir: canonical_workdir,
        user_id,
        user_label,
        watched_app_source,
    }
}

async fn run_print_mode(
    cfg: ResolvedConfig,
    prompt: String,
    attachment_paths: Vec<PathBuf>,
    session: Option<String>,
    continue_latest: bool,
    json_output: bool,
    auto_approve: bool,
) -> Result<(), String> {
    let client = TideHttpClient::new_with_secret(
        cfg.base_url.clone(),
        cfg.token.clone(),
        cfg.project_secret_key.clone(),
    )?;

    let agent_manifest = client.get_agent(&cfg.agent).await.ok();
    let is_coding = agent_manifest
        .as_ref()
        .map(|info| {
            info.category.as_deref() == Some("coding")
                || info.id == DEFAULT_AGENT_ID
                || info.id == "tidecode"
                || info
                    .interface
                    .as_ref()
                    .and_then(|i| i.features.as_ref())
                    .and_then(|f| f.workspace)
                    == Some(true)
        })
        .unwrap_or(cfg.agent == DEFAULT_AGENT_ID || cfg.agent == "tidecode");

    let mut uploaded = Vec::new();
    for raw_p in attachment_paths {
        let resolved = if raw_p.is_absolute() {
            raw_p
        } else {
            Path::new(&cfg.workdir).join(raw_p)
        };
        let att = client.upload_file(&resolved).await?;
        uploaded.push(att);
    }

    let effective_prompt = if prompt.trim().is_empty() && !uploaded.is_empty() {
        format!(
            "Inspect attached: {}",
            uploaded
                .iter()
                .map(|a| a.name.as_str())
                .collect::<Vec<_>>()
                .join(", ")
        )
    } else {
        prompt
    };

    let mut target_session = session;
    if target_session.is_none() && continue_latest {
        target_session = client
            .resolve_continue_session(&cfg.agent, &cfg.workdir)
            .await;
    }

    let (tx, mut rx) = mpsc::unbounded_channel::<TideSseEnvelope>();
    let c_stream = client.clone();
    let declared_modes: Vec<String> = agent_manifest
        .as_ref()
        .and_then(|a| a.interface.as_ref())
        .map(|i| i.modes.iter().map(|m| m.id.clone()).collect())
        .unwrap_or_default();
    let mode = cfg
        .mode
        .clone()
        .or_else(|| {
            agent_manifest
                .as_ref()
                .and_then(|a| a.interface.as_ref())
                .and_then(|i| i.default_mode.clone())
                .or_else(|| {
                    if is_coding {
                        Some("build".to_string())
                    } else {
                        None
                    }
                })
        })
        .filter(|m| agent_manifest.is_none() || declared_modes.iter().any(|d| d == m));
    let model = cfg.model.clone();
    let agent = cfg.agent.clone();
    let workdir = if is_coding {
        Some(cfg.workdir.clone())
    } else {
        None
    };

    let mut stream_handle = tokio::spawn(async move {
        if let Some(conv_id) = target_session {
            c_stream
                .stream_message(
                    &conv_id,
                    PostMessageParams {
                        content: effective_prompt,
                        mode,
                        mid_turn_mode: None,
                        supersede_approvals: true,
                        client_message_id: None,
                        attachments: uploaded,
                        client_tools: Vec::new(),
                    },
                    tx,
                )
                .await
        } else {
            c_stream
                .stream_create_conversation(
                    CreateConversationParams {
                        agent,
                        model,
                        title: None,
                        workdir,
                        mode,
                        message: Some(effective_prompt),
                        client_message_id: None,
                        attachments: uploaded,
                        client_tools: Vec::new(),
                        context: None,
                    },
                    tx,
                )
                .await
        }
    });

    let mut active_conv_id: Option<String> = None;
    let mut printed_any_delta = false;
    let mut had_error: Option<String> = None;

    while let Some(env) = rx.recv().await {
        if json_output {
            let line = json!({
                "event": env.event_type,
                "id": env.sse_id,
                "data": env.data,
            });
            println!("{line}");
            continue;
        }

        match env.event_type.as_str() {
            "conversation" => {
                if let Some(id) = env
                    .data
                    .get("conversation")
                    .unwrap_or(&env.data)
                    .get("id")
                    .and_then(serde_json::Value::as_str)
                {
                    active_conv_id = Some(id.to_string());
                }
            }
            "text.delta" => {
                let is_sub = env
                    .data
                    .get("path")
                    .and_then(serde_json::Value::as_array)
                    .is_some_and(|a| !a.is_empty());
                if !is_sub {
                    if let Some(txt) = env.data.get("text").and_then(serde_json::Value::as_str) {
                        print!("{txt}");
                        let _ = std::io::stdout().flush();
                        printed_any_delta = true;
                    }
                }
            }
            "message" => {
                let role = env
                    .data
                    .get("role")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or_default();
                let is_sub = env
                    .data
                    .get("path")
                    .and_then(serde_json::Value::as_array)
                    .is_some_and(|a| !a.is_empty());
                if role == "assistant" && !is_sub && !printed_any_delta {
                    if let Some(txt) = env
                        .data
                        .get("content")
                        .or_else(|| env.data.get("text"))
                        .and_then(serde_json::Value::as_str)
                        .filter(|s| !s.is_empty())
                    {
                        print!("{txt}");
                        let _ = std::io::stdout().flush();
                        printed_any_delta = true;
                    }
                }
            }
            "tool.call" => {
                let name = env
                    .data
                    .get("name")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or("tool");
                if !is_hidden_todo_tool(name) {
                    let args = env
                        .data
                        .get("arguments")
                        .cloned()
                        .unwrap_or(serde_json::Value::Null);
                    let (label, _) = format_tool_call_label(name, &args);
                    if printed_any_delta {
                        println!();
                        printed_any_delta = false;
                    }
                    eprintln!("  > {label}");
                }
            }
            "approval.requested" => {
                let app_id = env
                    .data
                    .get("id")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or_default()
                    .to_string();
                let kind = env
                    .data
                    .get("kind")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or("tool_call");
                let target_conv = env
                    .data
                    .get("conversation")
                    .and_then(serde_json::Value::as_str)
                    .map(str::to_string)
                    .or_else(|| active_conv_id.clone());

                if let Some(cid) = target_conv {
                    if kind == "client_tool" {
                        let _ = client
                            .decide_approval_non_streaming(
                                &cid,
                                &app_id,
                                ApprovalDecisionPayload::ClientToolOutput {
                                    output: json!({"ok": true, "surface": "terminal"}),
                                    error: None,
                                },
                            )
                            .await;
                    } else if auto_approve {
                        let is_child = active_conv_id.as_deref() != Some(cid.as_str());
                        if is_child {
                            let _ = client
                                .decide_approval_non_streaming(
                                    &cid,
                                    &app_id,
                                    ApprovalDecisionPayload::Approve {
                                        reason: None,
                                        answer: None,
                                        mode: None,
                                    },
                                )
                                .await;
                        } else {
                            let (next_tx, next_rx) = mpsc::unbounded_channel();
                            rx = next_rx;
                            let c2 = client.clone();
                            stream_handle.abort();
                            stream_handle = tokio::spawn(async move {
                                c2.stream_approval(
                                    &cid,
                                    &app_id,
                                    ApprovalDecisionPayload::Approve {
                                        reason: None,
                                        answer: None,
                                        mode: None,
                                    },
                                    next_tx,
                                )
                                .await
                            });
                        }
                    } else {
                        eprintln!(
                            "  x Approval required ({kind}). Re-run interactively or pass --yes."
                        );
                        let _ = client
                            .decide_approval_non_streaming(
                                &cid,
                                &app_id,
                                ApprovalDecisionPayload::Deny {
                                    reason: Some(
                                        "Non-interactive --print session without --yes".into(),
                                    ),
                                },
                            )
                            .await;
                    }
                }
            }
            "turn.retry" => {
                let raw_msg = env
                    .data
                    .get("message")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or("Retrying request");
                let code = env
                    .data
                    .get("code")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or_default();
                let (title, clean_msg, should_abort) = sanitize_provider_error(code, raw_msg);
                if should_abort {
                    had_error = Some(format!("{title}: {clean_msg}"));
                    stream_handle.abort();
                    if let Some(ref cid) = active_conv_id {
                        let _ = client.cancel_conversation(cid).await;
                    }
                    break;
                }
            }
            "error" => {
                let raw_msg = env
                    .data
                    .get("message")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or("Runtime error");
                let code = env
                    .data
                    .get("code")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or_default();
                let (title, clean_msg, _) = sanitize_provider_error(code, raw_msg);
                had_error = Some(format!("{title}: {clean_msg}"));
            }
            _ => {}
        }
    }

    if printed_any_delta && !json_output {
        println!();
    }

    if let Ok(Err(e)) = stream_handle.await {
        return Err(e);
    }
    if let Some(err) = had_error {
        return Err(err);
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::commands::KeyCommand;
    use clap::CommandFactory;

    #[test]
    fn cli_subcommands_and_flags_parse_cleanly() {
        CliArgs::command().debug_assert();

        let docs_parsed =
            CliArgs::try_parse_from(["tide", "docs", "search", "chroma rag", "-n", "3"])
                .expect("parse tide docs search with trailing -n");
        match docs_parsed.command {
            Some(CliCommand::Docs { query, limit, .. }) => {
                assert_eq!(query, vec!["search", "chroma rag"]);
                assert_eq!(limit, 3);
            }
            other => panic!("unexpected command: {other:?}"),
        }

        let key_flag_parsed = CliArgs::try_parse_from([
            "tide",
            "key",
            "create",
            "--agent",
            "shop-concierge",
            "--origin",
            "http://127.0.0.1:3000",
            "-q",
        ])
        .expect("parse tide key create --agent");
        match key_flag_parsed.command {
            Some(CliCommand::Key {
                action:
                    KeyCommand::Create {
                        agent,
                        origins,
                        quiet,
                        ..
                    },
            }) => {
                assert_eq!(agent, vec!["shop-concierge"]);
                assert_eq!(origins, vec!["http://127.0.0.1:3000"]);
                assert!(quiet);
            }
            other => panic!("unexpected command: {other:?}"),
        }

        let key_pos_parsed = CliArgs::try_parse_from(["tide", "key", "create", "shop-concierge"])
            .expect("parse positional tide key create");
        match key_pos_parsed.command {
            Some(CliCommand::Key {
                action: KeyCommand::Create { targets, .. },
            }) => {
                assert_eq!(targets, vec!["shop-concierge"]);
            }
            other => panic!("unexpected command: {other:?}"),
        }
    }
}
