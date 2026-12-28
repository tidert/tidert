use std::io::{IsTerminal, Read, Write};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::Duration;

use clap::Subcommand;
use crossterm::event::{self, Event, KeyCode, KeyModifiers};
use serde_json::{json, Value};

use crate::client::TideHttpClient;
use crate::config::{
    active_gateway_url_for_runtime, clear_stored_auth, cli_version,
    discover_tide_dev_gateway_url_for_runtime, explicit_url_configured, go_arch_name, go_os_name,
    is_tide_dev_runtime_url, load_stored_auth, normalize_base_url, save_legacy_tide_credentials,
    save_stored_auth, tcp_reachable, tide_dev_admin_key, tide_home_dir, try_mint_local_dev_token,
    ResolvedConfig,
};
use crate::crypto::sha256_hex;
use crate::daemon::{
    bind_loopback_oauth_callback_listener, ensure_local_daemon, find_tided_binary,
    launch_set_cookie_seeded_oauth, managed_daemon_dir, managed_daemon_log_path,
    open_url_in_browser, read_local_gh_cli_token, refresh_managed_project_key, scaffold_app_yaml,
    stop_managed_daemon, wait_for_oauth_callback,
};
use crate::devstack::{
    parse_local_models, refresh_devstack_project_key, run_dev_command, DevOptions, DevPaths,
};
use crate::state::{format_relative_timestamp, format_tokens, truncate_one_line};

#[derive(Debug, Subcommand, Clone)]
pub enum CliCommand {
    /// Interactive studio to build, code, lint and test TideRT agents (`app.yaml`, skills, and code)
    Build {
        /// Optional target project folder or initial build brief
        #[arg(trailing_var_arg = true)]
        prompt: Vec<String>,
    },

    /// Launch interactive adaptive /v1 chat for an installed agent or local app.yaml
    #[command(visible_alias = "run")]
    Chat {
        /// Agent ID or path to an app.yaml / app folder
        target: Option<String>,
        /// Optional initial prompt
        #[arg(trailing_var_arg = true)]
        prompt: Vec<String>,
    },

    /// Start the runtime, the gateway and its dashboard on this machine
    Dev {
        /// Do not open the browser
        #[arg(long = "no-open")]
        no_open: bool,
        /// host:port of another model server on your machine the gateway may call, besides Ollama, LM Studio and llama.cpp
        #[arg(long = "local-model")]
        local_models: Vec<String>,
        /// Let the gateway call no model server on this machine
        #[arg(long = "no-local-models")]
        no_local_models: bool,
        /// Print the one-time sign-in link (valid 2 minutes, once)
        #[arg(long = "print-link")]
        print_link: bool,
    },

    /// Live agent builder mode: watch app.yaml & skills, auto-reload on save, and chat interactively
    Watch {
        /// Path to app.yaml or app folder (defaults to current directory)
        #[arg(default_value = ".")]
        path: PathBuf,
    },

    /// Scaffold a new TideRT app.yaml project
    Init {
        /// Target folder (defaults to current directory)
        #[arg(default_value = ".")]
        dir: PathBuf,
        /// Application ID
        #[arg(long = "id")]
        app_id: Option<String>,
        /// Template profile: coding, assistant, or rag
        #[arg(long = "template", short = 't', default_value = "assistant")]
        template: String,
    },

    /// List installed applications / /v1 agents
    #[command(visible_aliases = ["apps", "agents"])]
    List {
        /// Include disabled apps when querying a local daemon
        #[arg(long = "all")]
        all: bool,
    },

    /// Install or upgrade an app.yaml folder or file on the daemon
    Install {
        /// Path to app.yaml or folder containing app.yaml
        source: String,
    },

    /// Remove an installed app from the daemon
    Uninstall {
        /// Application ID
        app_id: String,
        /// Also delete stored sessions and workspace data
        #[arg(long = "purge")]
        purge: bool,
    },

    /// Write the gateway's setup into a project folder for git: providers, keys by name only, tiers, models with their routes, plans and settings
    Export {
        /// Project folder (defaults to the current directory)
        dir: Option<String>,
        /// Environment whose own values (local addresses) go to env/<name>.yaml
        #[arg(long = "env", default_value = "local")]
        env: String,
        /// Gateway to read (defaults to the gateway of `tide dev`); its admin key comes from TIDE_GATEWAY_ADMIN_KEY
        #[arg(long = "gateway", env = "TIDE_GATEWAY_URL")]
        gateway: Option<String>,
        /// Also delete the files of objects that no longer exist in the gateway
        #[arg(long = "prune")]
        prune: bool,
    },

    /// Show what `tide apply` would change in a gateway, without changing anything
    Diff {
        /// Project folder (defaults to the current directory)
        dir: Option<String>,
        /// Environment: its values come from env/<name>.yaml and its gateway from tide.yaml
        #[arg(long = "env", default_value = "local")]
        env: String,
        /// Gateway to compare with; its admin key comes from TIDE_GATEWAY_ADMIN_KEY
        #[arg(long = "gateway", env = "TIDE_GATEWAY_URL")]
        gateway: Option<String>,
    },

    /// Make a gateway match the project folder: creates and updates, never deletes; --yes applies without asking
    Apply {
        /// Project folder (defaults to the current directory)
        dir: Option<String>,
        /// Environment: its values come from env/<name>.yaml and its gateway from tide.yaml
        #[arg(long = "env", default_value = "local")]
        env: String,
        /// Gateway to change; its admin key comes from TIDE_GATEWAY_ADMIN_KEY
        #[arg(long = "gateway", env = "TIDE_GATEWAY_URL")]
        gateway: Option<String>,
        /// Also apply the files' values over what was changed in the gateway since the last apply
        #[arg(long = "force")]
        force: bool,
        /// Seconds to wait when another apply holds the gateway (0 refuses at once)
        #[arg(long = "wait", default_value_t = 120)]
        wait: u64,
        #[arg(skip)]
        yes: bool,
    },

    /// Enable a disabled app
    Enable { app_id: String },

    /// Disable an app without uninstalling it
    Disable { app_id: String },

    /// Toggle Bring-Your-Own-Key (BYOK) on an app
    Byok {
        app_id: String,
        /// "on" or "off"
        state: String,
    },

    /// Show manifest details, modes, models, features, and docs of an app
    #[command(name = "app-info")]
    AppInfo { app_id: String },

    /// Show readiness checks and missing secrets for an app
    #[command(name = "app-status")]
    AppStatus { app_id: String },

    /// Recompile and hot-reload an installed app from disk
    #[command(name = "app-reload")]
    AppReload { app_id: String },

    /// Validate an app.yaml manifest with tided lint
    Lint {
        #[arg(default_value = ".")]
        path: PathBuf,
    },

    /// Manage sealed per-app secrets ({{secret.NAME}})
    Secret {
        #[command(subcommand)]
        action: SecretCommand,
    },

    /// Create server-side `/v1` project secret keys (`sk_...`) for installed agents
    Key {
        #[command(subcommand)]
        action: KeyCommand,
    },

    /// Browse, export, fork, replay, or delete /v1 conversations
    Sessions {
        #[command(subcommand)]
        action: Option<SessionsCommand>,
        /// Optional agent ID filter when listing directly
        agent: Option<String>,
        /// Maximum sessions to list
        #[arg(short = 'n', long = "limit", default_value_t = 25)]
        limit: usize,
    },

    /// Manage /v1 app connectors and local MCP servers
    Mcp {
        #[command(subcommand)]
        action: McpCommand,
    },

    /// Manage /v1 Knowledge Bases (list, ingest, semantic search, delete)
    Kb {
        #[command(subcommand)]
        action: KbCommand,
    },

    /// Manage the local tided runtime daemon (start, stop, restart, status, stats, logs)
    Daemon {
        #[command(subcommand)]
        action: DaemonCommand,
    },

    /// Show daemon statistics
    #[command(name = "daemon-stats")]
    DaemonStats,

    /// Show tide CLI version
    Version,

    /// Check for and apply TideRT updates
    Upgrade {
        /// Only check for updates, do not install
        #[arg(long = "check")]
        check: bool,
    },

    /// Check if the TideRT /v1 runtime is reachable
    Status,

    /// Run full system, daemon, auth, git, and tool diagnostics
    Doctor,

    /// Sign in to a TideRT runtime with a /v1 Bearer token
    Login {
        /// Save a /v1 Bearer token directly
        #[arg(long = "token")]
        token: Option<String>,
        /// Override /v1 server URL
        #[arg(long = "url")]
        url: Option<String>,
    },

    /// Sign out and remove stored local credentials
    Logout,

    /// Show the currently authenticated principal and active runtime
    Whoami,

    /// Update your /v1 user profile display name, locale, or timezone
    Profile {
        #[arg(long = "name")]
        display_name: Option<String>,
        #[arg(long = "locale")]
        locale: Option<String>,
        #[arg(long = "timezone")]
        timezone: Option<String>,
    },

    /// Show plan limits and real-time /v1 quota usage
    Usage {
        /// Also list the runtime's full /v1/plans catalog
        #[arg(long = "plans")]
        plans: bool,
    },

    /// List available LLM models or set your default model
    Models {
        /// Optional model ID to set as your saved default (e.g. `qwen2.5:7b`)
        set_model: Option<String>,
    },

    /// Statelessly invoke an agent (`POST /v1/agents/{agent}/invoke`)
    Invoke {
        agent: String,
        /// JSON input object
        #[arg(default_value = "{}")]
        input_json: String,
    },

    /// Call a stateless agent function (`POST /v1/agents/{agent}/functions/{fn}`)
    Call {
        agent: String,
        function: String,
        /// JSON arguments object
        #[arg(default_value = "{}")]
        args_json: String,
    },

    /// Resolve a public agent by custom domain or slug (`GET /v1/agents/lookup`)
    Lookup { host_or_slug: String },

    /// Browse or search official TideRT documentation compiled into `tide` (offline, section-targeted)
    Docs {
        /// Optional doc slug (e.g. `howtos/connect-your-saas`, `reference/modules/rag`, `api/reference/objects#approval`) or `search <keywords>` / `list [category]`
        query: Vec<String>,
        /// Search across doc titles, section headings, and content
        #[arg(short = 'q', long = "search")]
        search: Option<String>,
        /// Show only the section outline (`#anchor` and line counts) of a page
        #[arg(long = "outline")]
        outline: bool,
        /// Print the entire page without summarizing long reference pages
        #[arg(long = "full")]
        full: bool,
        /// Maximum search results to return
        #[arg(short = 'n', long = "limit", default_value_t = 10)]
        limit: usize,
    },

    /// Print an agent's machine-readable `llms.txt` (`GET /v1/agents/{agent}/llms.txt`)
    Llms { agent: String },

    /// Inspect a specific agent or user skill (`GET /v1/agents/{agent}/skills/{skill}`)
    Skill { agent: String, skill: String },

    /// Download a content-addressed file (`GET /v1/files/{hash}`)
    Download {
        hash: String,
        #[arg(short = 'o', long = "output")]
        output: PathBuf,
    },
}

#[derive(Debug, Subcommand, Clone)]
pub enum SecretCommand {
    List {
        app_id: String,
    },
    Get {
        app_id: String,
        key: String,
    },
    Set {
        app_id: String,
        key: String,
        /// Omit to enter masked on TTY or pipe via stdin
        value: Option<String>,
    },
    Delete {
        app_id: String,
        key: String,
    },
}

#[derive(Debug, Subcommand, Clone)]
pub enum KeyCommand {
    /// Create a server-side `/v1` project secret key (`sk_...`) scoped to one or more agents
    Create {
        /// Agent ID(s) (`app_id`) this key may access (positional or via `--agent`)
        #[arg(value_delimiter = ',')]
        targets: Vec<String>,
        /// Agent ID(s) (`app_id`) this key may access (repeatable or comma-separated)
        #[arg(long = "agent", value_delimiter = ',')]
        agent: Vec<String>,
        /// Allowed browser or desktop CORS origin(s), repeatable
        #[arg(long = "origin", value_delimiter = ',')]
        origins: Vec<String>,
        /// Optional human-readable label for the key's project
        #[arg(long = "name")]
        name: Option<String>,
        /// Optional path to runtime `config.yaml` (auto-detected from `tide dev` or `~/.tide/config.yaml` when omitted)
        #[arg(long = "config")]
        config: Option<PathBuf>,
        /// Print only the raw `sk_...` key on stdout
        #[arg(short = 'q', long = "quiet")]
        quiet: bool,
    },
}

#[derive(Debug, Subcommand, Clone)]
pub enum SessionsCommand {
    List {
        agent: Option<String>,
        #[arg(short = 'n', long = "limit", default_value_t = 25)]
        limit: usize,
    },
    Export {
        conversation_id: String,
        #[arg(short = 'o', long = "output")]
        output: Option<PathBuf>,
        #[arg(long = "format", default_value = "markdown")]
        format: String,
    },
    Fork {
        conversation_id: String,
        #[arg(long = "before-seq")]
        before_seq: Option<u64>,
        #[arg(long = "title")]
        title: Option<String>,
    },
    Replay {
        conversation_id: String,
        #[arg(long = "live")]
        live: bool,
        /// Replay recorded conversation history via `/v1/conversations/{id}/replay/history`
        #[arg(long = "history")]
        history: bool,
    },
    Queue {
        conversation_id: String,
    },
    FileOp {
        conversation_id: String,
        /// Operation name (e.g. mkdir, delete, rename)
        op: String,
        path: String,
        #[arg(long = "target")]
        target: Option<String>,
    },
    LinkFile {
        conversation_id: String,
        path: String,
    },
    Delete {
        conversation_id: String,
    },
}

#[derive(Debug, Subcommand, Clone)]
pub enum McpCommand {
    /// List both /v1 app connectors and local managed MCP servers
    List {
        #[arg(long = "agent")]
        agent: Option<String>,
    },
    /// Connect a /v1 app connector via Browser OAuth, `gh` CLI token, or explicit token
    Connect {
        connector: String,
        #[arg(long = "agent")]
        agent: Option<String>,
        #[arg(long = "token")]
        token: Option<String>,
        #[arg(long = "gh")]
        use_gh: bool,
    },
    /// Disconnect a /v1 app connector
    Disconnect {
        connector: String,
        #[arg(long = "agent")]
        agent: Option<String>,
    },
    /// Add a local managed MCP server (`stdio` command or `http`/`sse` URL)
    Add {
        id: String,
        /// Command binary (e.g. `npx`) or HTTP(S) endpoint URL
        target: String,
        /// Extra arguments for stdio command
        #[arg(trailing_var_arg = true)]
        args: Vec<String>,
    },
    /// Remove a local managed MCP server
    Remove { id: String },
    /// Probe/test a local managed MCP server and list discovered tool count
    Test { id: String },
    /// Start browser OAuth for a remote MCP server (with #464 cookie seeding)
    Oauth { id: String },
}

#[derive(Debug, Subcommand, Clone)]
pub enum KbCommand {
    List,
    Docs {
        kb: String,
    },
    Ingest {
        kb: String,
        /// Local file path or HTTP(S) URL
        source: String,
        #[arg(long = "name")]
        name: Option<String>,
    },
    Search {
        kb: String,
        query: String,
        #[arg(short = 'n', long = "limit", default_value_t = 5)]
        limit: usize,
    },
    Delete {
        kb: String,
        document_id: String,
    },
}

#[derive(Debug, Subcommand, Clone)]
pub enum DaemonCommand {
    Start,
    Stop,
    Restart,
    Status,
    Stats,
    Logs {
        #[arg(short = 'n', long = "lines", default_value_t = 60)]
        lines: usize,
    },
}

pub async fn execute_cli_subcommand(cmd: CliCommand, cfg: &ResolvedConfig) -> Result<(), String> {
    let mut active_token = cfg.token.clone();
    let mut active_secret = cfg.project_secret_key.clone();
    let auto_start_eligible = !explicit_url_configured(None)
        && !matches!(
            cmd,
            CliCommand::Dev { .. }
                | CliCommand::Init { .. }
                | CliCommand::Lint { .. }
                | CliCommand::Export { .. }
                | CliCommand::Diff { .. }
                | CliCommand::Apply { .. }
                | CliCommand::Key { .. }
                | CliCommand::Logout
                | CliCommand::Status
                | CliCommand::Doctor
                | CliCommand::Version
                | CliCommand::Upgrade { .. }
                | CliCommand::Daemon { .. }
                | CliCommand::DaemonStats
        );
    if auto_start_eligible && !tcp_reachable(&cfg.base_url) {
        if let Ok(Some(pk)) = ensure_local_daemon(&cfg.base_url, Path::new(&cfg.workdir)) {
            active_secret = Some(pk);
            if let Some((minted, label, uid)) =
                try_mint_local_dev_token(&cfg.base_url, Path::new(&cfg.workdir))
            {
                active_token = Some(minted.clone());
                let mut stored = load_stored_auth();
                stored.base_url = Some(cfg.base_url.clone());
                stored.token = Some(minted);
                stored.user_name = Some(label);
                stored.user_id = Some(uid);
                let _ = save_stored_auth(&stored);
            }
        }
    }

    let client =
        TideHttpClient::new_with_secret(cfg.base_url.clone(), active_token, active_secret)?;

    match cmd {
        CliCommand::Build { .. } | CliCommand::Chat { .. } | CliCommand::Watch { .. } => {
            unreachable!("handled directly by interactive/print launcher in main.rs")
        }

        CliCommand::Dev {
            no_open,
            local_models,
            no_local_models,
            print_link,
        } => {
            let parsed_models = parse_local_models(&local_models)?;
            run_dev_command(DevOptions {
                open: !no_open,
                print_link,
                local_models: parsed_models,
                no_local_models,
            })
            .await
        }

        CliCommand::Version => {
            println!("tide {} {}/{}", cli_version(), go_os_name(), go_arch_name());
            Ok(())
        }

        CliCommand::DaemonStats => {
            let stats = client.daemon_stats().await?;
            println!("Daemon stats:");
            if let Some(obj) = stats.as_object() {
                for (k, v) in obj {
                    let rendered = match v {
                        Value::String(s) => s.clone(),
                        other => other.to_string(),
                    };
                    println!("  {k}: {rendered}");
                }
            } else {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&stats).unwrap_or_default()
                );
            }
            Ok(())
        }

        CliCommand::Upgrade { check } => run_self_upgrade(check).await,

        CliCommand::Init {
            dir,
            app_id,
            template,
        } => {
            let inferred_id = app_id.unwrap_or_else(|| {
                std::fs::canonicalize(&dir)
                    .ok()
                    .unwrap_or_else(|| dir.clone())
                    .file_name()
                    .and_then(|n| n.to_str())
                    .unwrap_or("my-agent")
                    .to_lowercase()
                    .chars()
                    .map(|c| {
                        if c.is_ascii_alphanumeric() || c == '-' {
                            c
                        } else {
                            '-'
                        }
                    })
                    .collect::<String>()
            });
            let clean_id = inferred_id.trim_matches('-');
            let final_id = if clean_id.is_empty() {
                "my-agent"
            } else {
                clean_id
            };
            let created = scaffold_app_yaml(&dir, final_id, &template, cfg.model.as_deref())?;
            println!(
                "Created {} (app_id: {final_id}, template: {template})",
                created.display()
            );
            println!("Build & customize: tide build {}", dir.display());
            println!("Launch it now:     tide chat {final_id}");
            Ok(())
        }

        CliCommand::List { all } => {
            if let Ok(daemon_apps) = client.list_daemon_apps(all).await {
                if !daemon_apps.is_empty() {
                    println!(
                        "{:<18} {:<24} {:<10} {:<8} {:<6} CATEGORY",
                        "APP_ID", "NAME", "VERSION", "STATUS", "BYOK"
                    );
                    for a in daemon_apps {
                        println!(
                            "{:<18} {:<24} {:<10} {:<8} {:<6} {}",
                            truncate_one_line(&a.app_id, 17),
                            truncate_one_line(&a.name, 23),
                            truncate_one_line(&a.version, 9),
                            if a.enabled { "ON" } else { "OFF" },
                            if a.byok { "yes" } else { "no" },
                            if a.category.is_empty() {
                                "-"
                            } else {
                                &a.category
                            }
                        );
                    }
                    return Ok(());
                }
            }

            let agents = client.list_agents().await?;
            if agents.is_empty() {
                println!("No /v1 agents available on {}.", client.base_url());
                return Ok(());
            }
            println!(
                "{:<20} {:<26} {:<14} DESCRIPTION",
                "AGENT_ID", "NAME", "CATEGORY"
            );
            for a in agents {
                println!(
                    "{:<20} {:<26} {:<14} {}",
                    truncate_one_line(&a.id, 19),
                    truncate_one_line(&a.name, 25),
                    a.category.as_deref().unwrap_or("-"),
                    truncate_one_line(a.description.as_deref().unwrap_or(""), 48),
                );
            }
            Ok(())
        }

        CliCommand::Install { source } => {
            if !explicit_url_configured(None) {
                let _ = ensure_local_daemon(&cfg.base_url, Path::new(&cfg.workdir));
            }
            let resolved = if source.contains("://") {
                source
            } else {
                std::fs::canonicalize(&source)
                    .unwrap_or_else(|_| PathBuf::from(&source))
                    .to_string_lossy()
                    .to_string()
            };
            let app = client.install_daemon_app(&resolved).await?;
            for w in &app.warnings {
                eprintln!("warning: {w}");
            }
            if is_tide_dev_runtime_url(&cfg.base_url) {
                if let (Ok(root), Some(tided_bin)) = (
                    DevPaths::default_root(),
                    find_tided_binary(Path::new(&cfg.workdir)),
                ) {
                    let dev_paths = DevPaths::at(root);
                    let rt_port = crate::config::extract_socket_addr(&cfg.base_url)
                        .and_then(|a| a.rsplit(':').next()?.parse::<u16>().ok())
                        .unwrap_or(8000);
                    if refresh_devstack_project_key(&dev_paths, &tided_bin, rt_port, &[&app.app_id])
                        .is_ok()
                    {
                        if let Some((minted, label, uid)) =
                            try_mint_local_dev_token(&cfg.base_url, Path::new(&cfg.workdir))
                        {
                            let mut stored = load_stored_auth();
                            stored.base_url = Some(cfg.base_url.clone());
                            stored.token = Some(minted);
                            stored.user_name = Some(label);
                            stored.user_id = Some(uid);
                            let _ = save_stored_auth(&stored);
                        }
                    }
                }
            } else if let Ok(new_pk) =
                refresh_managed_project_key(Path::new(&cfg.workdir), &[&app.app_id], false)
            {
                let prev_pk = cfg.project_secret_key.as_deref();
                if prev_pk != Some(new_pk.as_str()) {
                    if let Some((minted, label, uid)) =
                        try_mint_local_dev_token(&cfg.base_url, Path::new(&cfg.workdir))
                    {
                        let mut stored = load_stored_auth();
                        stored.base_url = Some(cfg.base_url.clone());
                        stored.token = Some(minted);
                        stored.user_name = Some(label);
                        stored.user_id = Some(uid);
                        let _ = save_stored_auth(&stored);
                    }
                }
            }
            println!("installed {} ({}) v{}", app.app_id, app.name, app.version);
            println!("Launch it now: tide chat {}", app.app_id);
            Ok(())
        }

        CliCommand::Uninstall { app_id, purge } => {
            client.uninstall_daemon_app(&app_id, purge).await?;
            println!("uninstalled {app_id}");
            Ok(())
        }

        CliCommand::Enable { app_id } => {
            client.set_daemon_app_enabled(&app_id, true).await?;
            println!("enabled {app_id}");
            Ok(())
        }

        CliCommand::Disable { app_id } => {
            client.set_daemon_app_enabled(&app_id, false).await?;
            println!("disabled {app_id}");
            Ok(())
        }

        CliCommand::Byok { app_id, state } => {
            let on = matches!(state.to_lowercase().as_str(), "on" | "true" | "1" | "yes");
            client.set_daemon_app_byok(&app_id, on).await?;
            println!(
                "BYOK for {app_id}: {}",
                if on { "enabled" } else { "disabled" }
            );
            Ok(())
        }

        CliCommand::AppInfo { app_id } => {
            if let Ok(info) = client.get_agent(&app_id).await {
                println!("App ID:      {}", info.id);
                println!("Name:        {}", info.name);
                if let Some(ref cat) = info.category {
                    println!("Category:    {cat}");
                }
                if let Some(ref desc) = info.description {
                    println!("Description: {desc}");
                }
                if let Some(ref iface) = info.interface {
                    if let Some(ref wd) = iface.workdir_mode {
                        println!("Workdir:     {wd}");
                    }
                    if !iface.modes.is_empty() {
                        let modes: Vec<String> = iface
                            .modes
                            .iter()
                            .map(|m| {
                                if m.default {
                                    format!("{}*", m.id)
                                } else {
                                    m.id.clone()
                                }
                            })
                            .collect();
                        println!("Modes:       {}", modes.join(", "));
                    }
                    if !iface.models.is_empty() {
                        let models: Vec<&str> =
                            iface.models.iter().map(|m| m.id.as_str()).collect();
                        println!("Models:      {}", models.join(", "));
                    }
                    if !iface.slash_commands.is_empty() {
                        let cmds: Vec<&str> = iface
                            .slash_commands
                            .iter()
                            .map(|s| s.command.as_str())
                            .collect();
                        println!("Commands:    {}", cmds.join(", "));
                    }
                    if let Some(ref g) = iface.greeting {
                        println!("Greeting:    {g}");
                    }
                }
                if let Ok(daemon_rec) = client.get_daemon_app(&app_id).await {
                    println!("Version:     {}", daemon_rec.version);
                    if !daemon_rec.author.is_empty() {
                        println!("Author:      {}", daemon_rec.author);
                    }
                    println!(
                        "Enabled:     {} (BYOK: {})",
                        daemon_rec.enabled, daemon_rec.byok
                    );
                    for w in &daemon_rec.warnings {
                        println!("Warning:     {w}");
                    }
                }
                if let Ok(conns) = client.list_connectors(&app_id).await {
                    if !conns.is_empty() {
                        let labels: Vec<String> = conns
                            .iter()
                            .map(|c| format!("{} ({})", c.id, c.status))
                            .collect();
                        println!("Connectors:  {}", labels.join(", "));
                    }
                }
                return Ok(());
            }

            // Fallback to `/api/apps/{id}` when `public_api` (`/v1`) is off on the daemon
            let daemon_rec = client.get_daemon_app(&app_id).await?;
            println!("App ID:      {}", daemon_rec.app_id);
            println!("Name:        {}", daemon_rec.name);
            println!("Version:     {}", daemon_rec.version);
            println!("Description: {}", daemon_rec.description);
            println!("Category:    {}", daemon_rec.category);
            println!("Author:      {}", daemon_rec.author);
            println!("Enabled:     {}", daemon_rec.enabled);
            println!("BYOK:        {}", daemon_rec.byok);
            for w in &daemon_rec.warnings {
                println!("Warning:     {w}");
            }
            Ok(())
        }

        CliCommand::AppStatus { app_id } => {
            let st = client.daemon_app_status(&app_id).await?;
            println!(
                "App ID: {}",
                st.get("app_id").and_then(Value::as_str).unwrap_or(&app_id)
            );
            println!(
                "Status: {}",
                st.get("status")
                    .and_then(Value::as_str)
                    .unwrap_or("unknown")
            );
            if let Some(checks) = st.get("checks").and_then(Value::as_object) {
                println!("Checks:");
                for (k, v) in checks {
                    let mark = if v.as_bool() == Some(true) {
                        "[ok]"
                    } else {
                        "[x]"
                    };
                    println!("  {mark} {k}");
                }
            }
            if let Some(missing) = st.get("missing_secrets").and_then(Value::as_array) {
                for m in missing.iter().filter_map(Value::as_str) {
                    println!("Missing secret: run `tide secret set {app_id} {m}`");
                }
            }
            Ok(())
        }

        CliCommand::AppReload { app_id } => {
            let app = client.reload_daemon_app(&app_id).await?;
            println!("reloaded {} ({}) v{}", app.app_id, app.name, app.version);
            Ok(())
        }

        CliCommand::Export {
            dir,
            env,
            gateway,
            prune,
        } => {
            let target = PathBuf::from(dir.unwrap_or_else(|| cfg.workdir.clone()));
            let manifest = crate::stack::project::read_manifest(&target)?;
            let (gateway_url, admin_key) = stack_gateway(cfg, gateway, &manifest, &env)?;
            let http = reqwest::Client::builder()
                .timeout(std::time::Duration::from_secs(30))
                .build()
                .map_err(|e| e.to_string())?;
            let snapshot = crate::stack::fetch_gateway(&http, &gateway_url, &admin_key).await?;
            let mut stack = crate::stack::Stack::new(&env);
            crate::stack::gateway::build(&snapshot, &mut stack);
            let report = crate::stack::write(&target, &stack, prune)?;
            println!(
                "Exported {} from {gateway_url} into {}",
                plural(stack.objects.len(), "object"),
                target.display()
            );
            for p in &report.created {
                println!("  + {}", p.display());
            }
            for p in &report.updated {
                println!("  ~ {}", p.display());
            }
            for p in &report.removed {
                println!("  - {}", p.display());
            }
            if report.unchanged > 0 {
                println!("  {} unchanged", plural(report.unchanged, "file"));
            }
            for p in &report.stale {
                println!(
                    "  ! {} is no longer in the gateway (kept; --prune deletes it)",
                    p.display()
                );
            }
            if !stack.key_vars.is_empty() {
                println!("{} to provide for each environment, listed in .env.example (values are never exported).", plural(stack.key_vars.len(), "secret"));
            }
            if !stack.env.is_empty() {
                println!(
                    "{} specific to `{env}` written to env/{}.yaml.",
                    plural(stack.env.len(), "value"),
                    crate::stack::file_name(&env)
                );
            }
            for n in &stack.notes {
                println!("note: {n}");
            }
            for (kind, field) in &stack.unknown {
                println!("warning: {kind}.{field} is not exported yet; this tide may be older than the gateway");
            }
            Ok(())
        }

        CliCommand::Diff { dir, env, gateway } => {
            let target = PathBuf::from(dir.unwrap_or_else(|| cfg.workdir.clone()));
            let run = stack_plan(cfg, &target, &env, gateway, false).await?;
            print_stack_plan(&run.gateway_url, &env, &run.plan);
            Ok(())
        }

        CliCommand::Apply {
            dir,
            env,
            gateway,
            force,
            wait,
            yes,
        } => {
            let target = PathBuf::from(dir.unwrap_or_else(|| cfg.workdir.clone()));
            let run = stack_plan(cfg, &target, &env, gateway.clone(), force).await?;
            let gateway_url = run.gateway_url.clone();
            print_stack_plan(&gateway_url, &env, &run.plan);
            refuse_conflicts(&run.plan, &env)?;
            let exec = crate::stack::plan::Executor {
                http: &run.http,
                base: gateway_url.clone(),
                admin_key: &run.admin_key,
                holder: None,
            };
            let traced = run.plan.trace != crate::stack::plan::TraceState::Unsupported;
            let revision = crate::stack::plan::git_revision(&target);
            let secrets = crate::stack::project::Secrets::load(&target, &env);
            if !traced {
                if run.plan.is_empty() {
                    return Ok(());
                }
                confirm_apply(&run.plan, &gateway_url, yes)?;
                return apply_stack(&run, &exec, &secrets, &revision, false, None).await;
            }
            if !run.plan.is_empty() {
                confirm_apply(&run.plan, &gateway_url, yes)?;
            }
            let lock = crate::stack::plan::Lock::new();
            let locked = exec
                .take_lock_waiting(&lock, std::time::Duration::from_secs(wait))
                .await?;
            let outcome = async {
                let fresh = stack_plan(cfg, &target, &env, gateway, force).await?;
                let fresh_exec = crate::stack::plan::Executor {
                    http: &fresh.http,
                    base: gateway_url.clone(),
                    admin_key: &fresh.admin_key,
                    holder: locked.then(|| lock.holder.clone()),
                };
                if crate::stack::plan::render(&fresh.plan) != crate::stack::plan::render(&run.plan)
                    || fresh.plan.resumed != run.plan.resumed
                {
                    println!("The gateway changed before this apply could start; the plan is now:");
                    print_stack_plan(&gateway_url, &env, &fresh.plan);
                    refuse_conflicts(&fresh.plan, &env)?;
                    if !fresh.plan.is_empty() {
                        confirm_apply(&fresh.plan, &gateway_url, yes)?;
                    }
                }
                if fresh.plan.is_empty() {
                    return crate::stack::plan::record_trace(
                        &fresh.plan,
                        &fresh_exec,
                        &revision,
                        0,
                    )
                    .await
                    .map(|_| ());
                }
                apply_stack(
                    &fresh,
                    &fresh_exec,
                    &secrets,
                    &revision,
                    true,
                    locked.then_some(&lock),
                )
                .await
            }
            .await;
            if locked {
                if let Err(e) = exec.release_lock(&lock).await {
                    eprintln!("warning: the gateway stays held until its hold expires: {e}");
                }
            }
            outcome
        }

        CliCommand::Lint { path } => {
            let Some(tided) = find_tided_binary(Path::new(&cfg.workdir)) else {
                return Err("`tided` binary not found on PATH to run manifest lint.".into());
            };
            let status = Command::new(tided)
                .arg("lint")
                .arg(&path)
                .status()
                .map_err(|e| format!("Failed running tided lint: {e}"))?;
            if !status.success() {
                return Err("Manifest validation failed".into());
            }
            Ok(())
        }

        CliCommand::Secret { action } => match action {
            SecretCommand::List { app_id } => {
                let secrets = client.list_app_secrets(&app_id).await?;
                if secrets.is_empty() {
                    println!("No secrets configured for {app_id}.");
                } else {
                    println!("Secrets for {app_id}:");
                    for k in secrets.keys() {
                        println!("  {k}");
                    }
                }
                Ok(())
            }
            SecretCommand::Get { app_id, key } => {
                let val = client.get_app_secret(&app_id, &key).await?;
                println!("{val}");
                Ok(())
            }
            SecretCommand::Set { app_id, key, value } => {
                let secret_val = match value {
                    Some(v) if !v.trim().is_empty() => v,
                    _ => read_secret_from_tty_or_stdin(&format!("Value for {key}: "))?,
                };
                client.set_app_secret(&app_id, &key, &secret_val).await?;
                println!("Secret {key} set for app {app_id}.");
                Ok(())
            }
            SecretCommand::Delete { app_id, key } => {
                client.delete_app_secret(&app_id, &key).await?;
                println!("Secret {key} deleted from app {app_id}.");
                Ok(())
            }
        },

        CliCommand::Sessions {
            action,
            agent,
            limit,
        } => {
            let act = action.unwrap_or(SessionsCommand::List { agent, limit });
            match act {
                SessionsCommand::List { agent, limit } => {
                    let target_agent = agent.as_deref().or(Some(cfg.agent.as_str()));
                    let page = client
                        .list_conversations(target_agent, None, limit, None)
                        .await?;
                    if page.data.is_empty() {
                        println!("No conversations found.");
                        return Ok(());
                    }
                    println!(
                        "{:<26} {:<16} {:<8} TITLE",
                        "CONVERSATION_ID", "STATUS", "UPDATED"
                    );
                    for c in page.data {
                        println!(
                            "{:<26} {:<16} {:<8} {}",
                            c.id,
                            c.status.as_deref().unwrap_or("idle"),
                            format_relative_timestamp(c.updated_at.as_deref()),
                            if c.title.trim().is_empty() {
                                "(untitled)"
                            } else {
                                c.title.as_str()
                            }
                        );
                    }
                    Ok(())
                }
                SessionsCommand::Export {
                    conversation_id,
                    output,
                    format,
                } => {
                    let content = client
                        .export_conversation(&conversation_id, &format)
                        .await?;
                    if let Some(path) = output {
                        std::fs::write(&path, content)
                            .map_err(|e| format!("Failed writing {}: {e}", path.display()))?;
                        println!("Exported to {}", path.display());
                    } else {
                        print!("{content}");
                    }
                    Ok(())
                }
                SessionsCommand::Fork {
                    conversation_id,
                    before_seq,
                    title,
                } => {
                    let summary = client
                        .fork_conversation(&conversation_id, before_seq, title.as_deref())
                        .await?;
                    println!("Forked conversation: {}", summary.id);
                    Ok(())
                }
                SessionsCommand::Replay {
                    conversation_id,
                    live,
                    history,
                } => {
                    let rep = if history {
                        client.run_replay_history(&conversation_id).await?
                    } else {
                        client.run_replay(&conversation_id, live).await?
                    };
                    println!(
                        "Replay status: {}",
                        rep.verdict
                            .as_deref()
                            .or(rep.status.as_deref())
                            .unwrap_or("completed")
                    );
                    for cmp in &rep.comparisons {
                        println!(
                            "  - {:<24} verdict={} same_args={}",
                            cmp.tool, cmp.verdict, cmp.same_args
                        );
                    }
                    Ok(())
                }
                SessionsCommand::Queue { conversation_id } => {
                    let items = client.list_queue(&conversation_id).await?;
                    if items.is_empty() {
                        println!("Queue is empty.");
                    } else {
                        for item in items {
                            println!("  [{}] {}", item.id, item.message);
                        }
                    }
                    Ok(())
                }
                SessionsCommand::FileOp {
                    conversation_id,
                    op,
                    path,
                    target,
                } => {
                    client
                        .session_file_op(&conversation_id, &op, &path, target.as_deref())
                        .await?;
                    println!("Applied {op} on {path}");
                    Ok(())
                }
                SessionsCommand::LinkFile {
                    conversation_id,
                    path,
                } => {
                    let out = client.link_session_file(&conversation_id, &path).await?;
                    println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
                    Ok(())
                }
                SessionsCommand::Delete { conversation_id } => {
                    client.delete_conversation(&conversation_id).await?;
                    println!("Deleted conversation {conversation_id}");
                    Ok(())
                }
            }
        }

        CliCommand::Mcp { action } => match action {
            McpCommand::List { agent } => {
                let target_agent = agent.as_deref().unwrap_or(&cfg.agent);
                if let Ok(conns) = client.list_connectors(target_agent).await {
                    println!("App Connectors ({target_agent}):");
                    if conns.is_empty() {
                        println!("  (none declared in app.yaml)");
                    } else {
                        for c in conns {
                            println!(
                                "  {:<18} provider={:<12} status={:<12} required={}",
                                c.id, c.provider, c.status, c.required
                            );
                        }
                    }
                }
                if let Ok(servers) = client.list_mcp_servers().await {
                    println!("\nManaged Local MCP Servers:");
                    if servers.is_empty() {
                        println!("  (none configured)");
                    } else {
                        for s in servers {
                            let tools = s
                                .tool_count
                                .map(|n| format!("{n} tools"))
                                .unwrap_or_else(|| "-".into());
                            println!(
                                "  {:<18} {:<16} {:<12} {}",
                                s.id,
                                s.transport,
                                s.status.as_deref().unwrap_or("ready"),
                                tools
                            );
                        }
                    }
                }
                Ok(())
            }
            McpCommand::Connect {
                connector,
                agent,
                token,
                use_gh,
            } => {
                let target_agent = agent.as_deref().unwrap_or(&cfg.agent);
                let direct_token = if use_gh {
                    Some(read_local_gh_cli_token().ok_or_else(|| {
                        "GitHub CLI (`gh auth token`) is not signed in".to_string()
                    })?)
                } else {
                    token
                };
                if let Some(tok) = direct_token {
                    client
                        .deposit_connector_token(target_agent, &connector, &tok)
                        .await?;
                    println!("Connected {connector} on {target_agent} via token.");
                    return Ok(());
                }

                let (return_url, listener) = bind_loopback_oauth_callback_listener()?;
                let init = client
                    .connect_connector_oauth(target_agent, &connector, Some(&return_url))
                    .await?;
                let Some(auth_url) = init.authorize_url() else {
                    println!("Connector {connector} is already connected.");
                    return Ok(());
                };
                println!("Opening browser to authorize {connector}...");
                open_url_in_browser(auth_url)?;
                let (state_cb, code) = tokio::task::spawn_blocking(move || {
                    wait_for_oauth_callback(listener, Duration::from_secs(180))
                })
                .await
                .map_err(|e| format!("Join error: {e}"))??;
                let final_state = if !state_cb.is_empty() {
                    state_cb
                } else {
                    init.state.unwrap_or_default()
                };
                client
                    .complete_connector_oauth(target_agent, &connector, &final_state, &code)
                    .await?;
                println!("Connected {connector} on {target_agent}.");
                Ok(())
            }
            McpCommand::Disconnect { connector, agent } => {
                let target_agent = agent.as_deref().unwrap_or(&cfg.agent);
                client
                    .disconnect_connector(target_agent, &connector)
                    .await?;
                println!("Disconnected {connector} on {target_agent}.");
                Ok(())
            }
            McpCommand::Add { id, target, args } => {
                let spec = if target.starts_with("http://") || target.starts_with("https://") {
                    let transport = if target.contains("/sse") {
                        "sse"
                    } else {
                        "streamable_http"
                    };
                    json!({
                        "id": id,
                        "transport": transport,
                        "url": target,
                    })
                } else {
                    json!({
                        "id": id,
                        "transport": "stdio",
                        "command": target,
                        "args": args,
                    })
                };
                client.upsert_mcp_server(spec).await?;
                println!("Added MCP server {id}.");
                Ok(())
            }
            McpCommand::Remove { id } => {
                client.delete_mcp_server(&id).await?;
                println!("Removed MCP server {id}.");
                Ok(())
            }
            McpCommand::Test { id } => {
                let res = client.test_mcp_server(&id).await?;
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
                Ok(())
            }
            McpCommand::Oauth { id } => {
                let (auth_url, state, raw_cookie) = client.start_mcp_server_oauth(&id).await?;
                launch_set_cookie_seeded_oauth(
                    &auth_url,
                    raw_cookie.as_deref(),
                    Some(state.as_str()).filter(|s| !s.is_empty()),
                )?;
                println!("Opened browser to complete MCP OAuth for {id}.");
                Ok(())
            }
        },

        CliCommand::Kb { action } => match action {
            KbCommand::List => {
                let kbs = client.list_knowledge_bases().await?;
                if kbs.is_empty() {
                    println!("No knowledge bases configured on this runtime.");
                } else {
                    println!("{:<22} NAME", "KB_ID");
                    for k in kbs {
                        println!(
                            "{:<22} {}",
                            k.id,
                            if k.name.is_empty() { &k.id } else { &k.name }
                        );
                    }
                }
                Ok(())
            }
            KbCommand::Docs { kb } => {
                let docs = client.list_kb_documents(&kb).await?;
                if docs.is_empty() {
                    println!("Knowledge base {kb} has no documents.");
                } else {
                    println!("{:<24} {:<12} {:<8} NAME", "DOC_ID", "STATUS", "CHUNKS");
                    for d in docs {
                        println!(
                            "{:<24} {:<12} {:<8} {}",
                            d.id,
                            d.status.as_deref().unwrap_or("ready"),
                            d.chunks
                                .map(|c| c.to_string())
                                .unwrap_or_else(|| "-".into()),
                            d.name
                        );
                    }
                }
                Ok(())
            }
            KbCommand::Ingest { kb, source, name } => {
                let is_url = source.starts_with("http://") || source.starts_with("https://");
                let (doc_name, payload) = if is_url {
                    let n = name.unwrap_or_else(|| source.clone());
                    (n, source)
                } else {
                    let p = PathBuf::from(&source);
                    let raw = std::fs::read_to_string(&p)
                        .map_err(|e| format!("Cannot read {}: {e}", p.display()))?;
                    let n = name.unwrap_or_else(|| {
                        p.file_name()
                            .and_then(|f| f.to_str())
                            .unwrap_or("document.txt")
                            .to_string()
                    });
                    (n, raw)
                };
                let doc = client
                    .ingest_kb_document(&kb, &doc_name, &payload, is_url)
                    .await?;
                println!("Ingested {} (id: {}) into {kb}", doc.name, doc.id);
                Ok(())
            }
            KbCommand::Search { kb, query, limit } => {
                let hits = client.search_kb(&kb, &query, limit).await?;
                if hits.is_empty() {
                    println!("No matching chunks.");
                } else {
                    for (i, h) in hits.iter().enumerate() {
                        let score = h
                            .score
                            .map(|s| format!("{s:.3}"))
                            .unwrap_or_else(|| "-".into());
                        let src = h.source.as_deref().unwrap_or("doc");
                        println!("#{} [score={score}] {src}", i + 1);
                        println!("  {}\n", truncate_one_line(h.text.trim(), 160));
                    }
                }
                Ok(())
            }
            KbCommand::Delete { kb, document_id } => {
                client.delete_kb_document(&kb, &document_id).await?;
                println!("Deleted document {document_id} from {kb}.");
                Ok(())
            }
        },

        CliCommand::Daemon { action } => match action {
            DaemonCommand::Start => {
                ensure_local_daemon(&cfg.base_url, Path::new(&cfg.workdir))?;
                if let Some((minted, label, uid)) =
                    try_mint_local_dev_token(&cfg.base_url, Path::new(&cfg.workdir))
                {
                    let mut stored = load_stored_auth();
                    stored.base_url = Some(cfg.base_url.clone());
                    stored.token = Some(minted);
                    stored.user_name = Some(label);
                    stored.user_id = Some(uid);
                    let _ = save_stored_auth(&stored);
                }
                println!(
                    "Local TideRT daemon running at {}",
                    client.daemon_root_url()
                );
                Ok(())
            }
            DaemonCommand::Stop => {
                let stopped = stop_managed_daemon()?;
                if stopped {
                    println!("Stopped managed local daemon.");
                } else {
                    println!("No managed daemon PID file found.");
                }
                Ok(())
            }
            DaemonCommand::Restart => {
                let _ = stop_managed_daemon();
                std::thread::sleep(Duration::from_millis(250));
                ensure_local_daemon(&cfg.base_url, Path::new(&cfg.workdir))?;
                if let Some((minted, label, uid)) =
                    try_mint_local_dev_token(&cfg.base_url, Path::new(&cfg.workdir))
                {
                    let mut stored = load_stored_auth();
                    stored.base_url = Some(cfg.base_url.clone());
                    stored.token = Some(minted);
                    stored.user_name = Some(label);
                    stored.user_id = Some(uid);
                    let _ = save_stored_auth(&stored);
                }
                println!("Restarted local daemon at {}", client.daemon_root_url());
                Ok(())
            }
            DaemonCommand::Status => {
                client.ping_daemon().await?;
                println!("Daemon is running at {}", client.daemon_root_url());
                Ok(())
            }
            DaemonCommand::Stats => {
                let stats = client.daemon_stats().await?;
                println!(
                    "{}",
                    serde_json::to_string_pretty(&stats).unwrap_or_default()
                );
                Ok(())
            }
            DaemonCommand::Logs { lines } => {
                let p = managed_daemon_log_path();
                let raw = std::fs::read_to_string(&p)
                    .map_err(|e| format!("Cannot read {}: {e}", p.display()))?;
                let all: Vec<&str> = raw.lines().collect();
                let skip = all.len().saturating_sub(lines);
                for l in &all[skip..] {
                    println!("{l}");
                }
                Ok(())
            }
        },

        CliCommand::Status => {
            client.ping_daemon().await.map_err(|_| {
                format!(
                    "daemon NOT reachable at {}\nIs it running? Try: tide dev",
                    client.daemon_root_url()
                )
            })?;
            println!("daemon is running at {}", client.daemon_root_url());
            Ok(())
        }

        CliCommand::Doctor => {
            println!("TideRT Doctor");
            println!("------------------------");
            println!(
                "CLI:       tide {} {}/{}",
                cli_version(),
                go_os_name(),
                go_arch_name()
            );
            println!("Endpoint:  {}", client.base_url());
            match client.ping_daemon().await {
                Ok(()) => println!("Daemon:    reachable"),
                Err(e) => println!("Daemon:    NOT REACHABLE ({e})"),
            }
            match find_tided_binary(Path::new(&cfg.workdir)) {
                Some(p) => println!("tided bin: {}", p.display()),
                None => println!("tided bin: not found locally (remote mode only)"),
            }
            match client.get_me().await {
                Ok(me) => {
                    let who = me
                        .user
                        .as_ref()
                        .and_then(|u| {
                            u.email
                                .as_deref()
                                .or(u.name.as_deref())
                                .or(Some(u.id.as_str()))
                        })
                        .or(me.kind.as_deref())
                        .unwrap_or("authenticated");
                    println!("Auth:      ok ({who})");
                }
                Err(e) => println!("Auth:      unauthenticated ({e})"),
            }
            if let Ok(agents) = client.list_agents().await {
                let ids: Vec<&str> = agents.iter().map(|a| a.id.as_str()).collect();
                println!("Agents:    {} ({})", agents.len(), ids.join(", "));
            }
            for bin in ["git", "rg", "gh"] {
                let ok = Command::new(bin)
                    .arg("--version")
                    .stdout(std::process::Stdio::null())
                    .stderr(std::process::Stdio::null())
                    .status()
                    .is_ok_and(|s| s.success());
                println!(
                    "Tool {:<5} {}",
                    format!("{bin}:"),
                    if ok {
                        "installed"
                    } else {
                        "missing (optional)"
                    }
                );
            }
            Ok(())
        }

        CliCommand::Login { token, url } => {
            let target_url = url
                .as_deref()
                .map(normalize_base_url)
                .unwrap_or_else(|| cfg.base_url.clone());
            let mut stored = load_stored_auth();
            stored.base_url = Some(target_url.clone());

            let tok = match token {
                Some(t) if !t.trim().is_empty() => t.trim().to_string(),
                _ => read_secret_from_tty_or_stdin("Bearer Token: ")?,
            };

            let verify_client = TideHttpClient::new(target_url.clone(), Some(tok.clone()))?;
            match verify_client.get_me().await {
                Ok(me) => {
                    if let Some(ref u) = me.user {
                        stored.user_id = Some(u.id.clone());
                        stored.user_name = u.name.clone();
                        stored.user_email = u.email.clone();
                    }
                }
                Err(_) => {
                    // Fallback verification against `/api/apps` for daemons running without `/v1` (`public_api`)
                    verify_client.list_daemon_apps(false).await?;
                }
            }
            stored.token = Some(tok.clone());
            save_stored_auth(&stored)?;
            let _ = save_legacy_tide_credentials(
                &tok,
                stored.user_id.as_deref(),
                stored.user_name.as_deref(),
                stored.user_email.as_deref(),
            );
            let who = stored
                .user_email
                .as_deref()
                .or(stored.user_name.as_deref())
                .or(stored.user_id.as_deref())
                .unwrap_or("this token");
            println!("signed in to {target_url} as {who}");
            Ok(())
        }

        CliCommand::Logout => {
            if let Some(ref uid) = cfg.user_id {
                let _ = client.delete_account_session(uid).await;
                let _ = client.sign_out_user(uid).await;
            }
            clear_stored_auth()?;
            println!("Signed out and cleared local credentials.");
            Ok(())
        }

        CliCommand::Whoami => {
            println!("Endpoint: {}", client.base_url());
            match client.get_me().await {
                Ok(me) => {
                    println!("Kind:     {}", me.kind.as_deref().unwrap_or("user"));
                    if let Some(u) = me.user {
                        println!("User ID:  {}", u.id);
                        if let Some(name) = u.name {
                            println!("Name:     {name}");
                        }
                        if let Some(email) = u.email {
                            println!("Email:    {email}");
                        }
                    }
                    if let Some(plan) = me.plan {
                        println!(
                            "Plan:     {}",
                            plan.name
                                .as_deref()
                                .or(plan.key.as_deref())
                                .unwrap_or("default")
                        );
                    }
                    if !me.agents.is_empty() {
                        println!("Agents:   {}", me.agents.join(", "));
                    }
                }
                Err(e) => {
                    println!("Not signed in ({e}). Run `tide login --url <url> --token <token>`.");
                }
            }
            Ok(())
        }

        CliCommand::Profile {
            display_name,
            locale,
            timezone,
        } => {
            let me = client
                .patch_me(
                    display_name.as_deref(),
                    locale.as_deref(),
                    timezone.as_deref(),
                )
                .await?;
            println!("{}", serde_json::to_string_pretty(&me).unwrap_or_default());
            Ok(())
        }

        CliCommand::Usage { plans } => {
            if plans {
                let catalog = client.list_plans().await?;
                if catalog.is_empty() {
                    println!("No public plans published by this runtime.");
                } else {
                    for p in catalog {
                        println!(
                            "Plan {} ({}) {}",
                            p.key,
                            p.name,
                            if p.is_default { "[default]" } else { "" }
                        );
                        for lim in p.limits {
                            println!(
                                "  {:<18} ({:<7}) limit={}",
                                lim.counter,
                                lim.period,
                                format_tokens(lim.amount)
                            );
                        }
                    }
                }
            }
            let me = client.get_me().await?;
            let uid = me
                .user
                .as_ref()
                .map(|u| u.id.clone())
                .or_else(|| cfg.user_id.clone());
            if let Some(ref user_id) = uid {
                if let Ok(usage) = client.get_user_usage(user_id).await {
                    println!(
                        "User: {} | Plan: {}",
                        usage.user.as_deref().unwrap_or(user_id),
                        usage
                            .plan_name
                            .as_deref()
                            .or(usage.plan.as_deref())
                            .unwrap_or("free")
                    );
                    if usage.usage.is_empty() {
                        println!("No metered quota counters active.");
                    } else {
                        for line in usage.usage {
                            let lim = line
                                .limit
                                .map(format_tokens)
                                .unwrap_or_else(|| "unlimited".into());
                            println!(
                                "  {:<18} ({:<7}) {} / {}",
                                line.counter,
                                line.period,
                                format_tokens(line.used),
                                lim
                            );
                        }
                    }
                    return Ok(());
                }
            }
            if let Some(plan) = me.plan {
                println!(
                    "Plan: {}",
                    plan.name
                        .as_deref()
                        .or(plan.key.as_deref())
                        .unwrap_or("default")
                );
                for line in plan.usage {
                    let lim = line
                        .limit
                        .map(format_tokens)
                        .unwrap_or_else(|| "unlimited".into());
                    println!(
                        "  {:<18} ({:<7}) {} / {}",
                        line.counter,
                        line.period,
                        format_tokens(line.used),
                        lim
                    );
                }
            } else {
                println!("No quota limits active on this runtime.");
            }
            Ok(())
        }

        CliCommand::Models { set_model } => {
            if let Some(chosen) = set_model.filter(|s| !s.trim().is_empty()) {
                let mut stored = load_stored_auth();
                stored.model = Some(chosen.trim().to_string());
                save_stored_auth(&stored)?;
                println!("Default model set to `{}`", chosen.trim());
                return Ok(());
            }
            let active = cfg
                .model
                .as_deref()
                .unwrap_or("none: add a model in the dashboard of `tide dev`");
            let mut app_models = Vec::new();
            if let Ok(info) = client.get_agent(&cfg.agent).await {
                if let Some(iface) = info.interface {
                    for m in iface.models {
                        if !m.id.contains("{{") {
                            app_models.push((m.id, m.default));
                        }
                    }
                }
            }
            let gw_url = active_gateway_url_for_runtime(client.base_url());
            let gw_models = client.fetch_gateway_models(&gw_url).await;

            println!("Active model: {active}\n");
            if !app_models.is_empty() {
                println!("Recommended by app `{}`:", cfg.agent);
                for (id, is_def) in &app_models {
                    let act = if id == active { " [active]" } else { "" };
                    let def = if *is_def { " [default]" } else { "" };
                    println!("  - {id}{act}{def}");
                }
                println!();
            }
            if !gw_models.is_empty() {
                println!("Gateway catalog ({} models, {gw_url}):", gw_models.len());
                for id in gw_models {
                    if !app_models.iter().any(|(a, _)| a == &id) {
                        let act = if id == active { " [active]" } else { "" };
                        println!("  - {id}{act}");
                    }
                }
            }
            println!("\nSwitch model anytime: `tide models <model-id>`, `tide -m <model-id>`, or `/model` (`Alt+M`) in chat.");
            Ok(())
        }

        CliCommand::Invoke { agent, input_json } => {
            let input: Value = serde_json::from_str(&input_json)
                .map_err(|e| format!("Invalid JSON input: {e}"))?;
            let out = client.invoke_agent(&agent, input).await?;
            println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
            Ok(())
        }

        CliCommand::Call {
            agent,
            function,
            args_json,
        } => {
            let args: Value = serde_json::from_str(&args_json)
                .map_err(|e| format!("Invalid JSON arguments: {e}"))?;
            let out = client.call_agent_function(&agent, &function, args).await?;
            println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
            Ok(())
        }

        CliCommand::Lookup { host_or_slug } => {
            let info = client.lookup_agent(&host_or_slug).await?;
            println!(
                "{}",
                serde_json::to_string_pretty(&info).unwrap_or_default()
            );
            Ok(())
        }

        CliCommand::Docs {
            query,
            search,
            outline,
            full,
            limit,
        } => execute_docs_subcommand(&query, search.as_deref(), outline, full, limit),

        CliCommand::Key { action } => execute_key_subcommand(action, cfg),

        CliCommand::Llms { agent } => {
            let txt = client.get_agent_llms_txt(&agent).await?;
            print!("{txt}");
            if !txt.ends_with('\n') {
                println!();
            }
            Ok(())
        }

        CliCommand::Skill { agent, skill } => {
            let item = client.get_skill(&agent, &skill).await?;
            println!("# {} ({})", item.name, item.description);
            if let Some(body) = item.instructions {
                println!("\n{body}");
            }
            Ok(())
        }

        CliCommand::Download { hash, output } => {
            let bytes = client.download_file(&hash).await?;
            std::fs::write(&output, &bytes)
                .map_err(|e| format!("Failed writing {}: {e}", output.display()))?;
            println!("Saved {} bytes to {}", bytes.len(), output.display());
            Ok(())
        }
    }
}

pub fn execute_docs_subcommand(
    query: &[String],
    explicit_search: Option<&str>,
    outline: bool,
    full: bool,
    limit: usize,
) -> Result<(), String> {
    if let Some(q) = explicit_search.map(str::trim).filter(|s| !s.is_empty()) {
        print!("{}", crate::docs::search_embedded_docs(q, limit));
        return Ok(());
    }

    if query.is_empty() {
        print!("{}", crate::docs::format_catalog_index(None));
        return Ok(());
    }

    let first = query[0].trim();
    if first.eq_ignore_ascii_case("list") {
        let cat = query.get(1).map(|s| s.as_str());
        print!("{}", crate::docs::format_catalog_index(cat));
        return Ok(());
    }

    if first.eq_ignore_ascii_case("search") {
        let q = query[1..].join(" ");
        print!("{}", crate::docs::search_embedded_docs(q.trim(), limit));
        return Ok(());
    }

    // Multiple words without `#` or `/` -> treat as a search query
    if query.len() > 1 && !first.contains('/') && !first.contains('#') {
        let q = query.join(" ");
        print!("{}", crate::docs::search_embedded_docs(q.trim(), limit));
        return Ok(());
    }

    let joined = query.join(" ");
    let (target_slug, section_part) = match joined.trim().split_once('#') {
        Some((s, sec)) => (s.trim(), Some(sec.trim())),
        None => (joined.trim(), None),
    };

    match crate::docs::resolve_doc(target_slug) {
        Ok(doc) => {
            let rendered = crate::docs::format_doc_view(doc, section_part, outline, full)?;
            print!("{rendered}");
            Ok(())
        }
        Err(candidates) if !candidates.is_empty() => {
            println!("Pages under `{target_slug}` ({}):\n", candidates.len());
            for d in candidates {
                if d.description.is_empty() {
                    println!("  - `tide docs {}` : {}", d.slug, d.title);
                } else {
                    println!(
                        "  - `tide docs {}` : {} ({})",
                        d.slug, d.title, d.description
                    );
                }
            }
            Ok(())
        }
        Err(_) => {
            let fallback = crate::docs::search_embedded_docs(target_slug, limit.min(8));
            Err(format!(
                "No exact TideRT doc page `{target_slug}`.\n\n{fallback}"
            ))
        }
    }
}

/// Reads a secret or token from the TTY with echo disabled (via Crossterm raw mode)
/// or from piped `stdin`, so secrets never appear in shell history or terminal scrollback.
pub fn read_secret_from_tty_or_stdin(prompt: &str) -> Result<String, String> {
    if !std::io::stdin().is_terminal() {
        let mut buf = String::new();
        std::io::stdin()
            .read_to_string(&mut buf)
            .map_err(|e| format!("Failed reading stdin: {e}"))?;
        let trimmed = buf.trim().to_string();
        if trimmed.is_empty() {
            return Err("Empty secret piped on stdin".into());
        }
        return Ok(trimmed);
    }

    eprint!("{prompt}");
    let _ = std::io::stderr().flush();
    crossterm::terminal::enable_raw_mode().map_err(|e| format!("TTY raw mode error: {e}"))?;
    let mut value = String::new();
    let res = loop {
        match event::read() {
            Ok(Event::Key(k)) => {
                if k.modifiers.contains(KeyModifiers::CONTROL)
                    && matches!(k.code, KeyCode::Char('c' | 'C' | 'd' | 'D'))
                {
                    break Err("Cancelled".to_string());
                }
                match k.code {
                    KeyCode::Enter => break Ok(()),
                    KeyCode::Backspace => {
                        value.pop();
                    }
                    KeyCode::Char(c) if !c.is_control() => {
                        value.push(c);
                    }
                    _ => {}
                }
            }
            Ok(Event::Paste(p)) => {
                value.push_str(p.trim());
            }
            Ok(_) => {}
            Err(e) => break Err(format!("TTY read error: {e}")),
        }
    };
    let _ = crossterm::terminal::disable_raw_mode();
    eprintln!();
    res?;
    let trimmed = value.trim().to_string();
    if trimmed.is_empty() {
        return Err("Empty value entered".into());
    }
    Ok(trimmed)
}

fn parse_semver_tuple(v: &str) -> Option<(u64, u64, u64)> {
    let clean = v.trim().trim_start_matches('v');
    let core = clean.split('-').next().unwrap_or(clean);
    let mut parts = core.split('.');
    let major = parts.next()?.parse().ok()?;
    let minor = parts.next()?.parse().ok()?;
    let patch = parts.next()?.parse().ok()?;
    Some((major, minor, patch))
}

async fn run_self_upgrade(check_only: bool) -> Result<(), String> {
    let current = cli_version();
    if current == "dev" {
        println!("tide upgrade: development build - skipping update check");
        return Ok(());
    }
    let http = reqwest::Client::builder()
        .timeout(Duration::from_secs(60))
        .user_agent(format!("tide/{current}"))
        .build()
        .map_err(|e| format!("HTTP client init: {e}"))?;

    let latest_resp = http
        .get("https://api.github.com/repos/tidert/tidert/releases/latest")
        .send()
        .await
        .map_err(|e| format!("checking for updates: {e}"))?;
    if !latest_resp.status().is_success() {
        return Err(format!(
            "checking for updates: GitHub answered {}",
            latest_resp.status()
        ));
    }
    let body: Value = latest_resp
        .json()
        .await
        .map_err(|e| format!("decoding release metadata: {e}"))?;
    let Some(tag) = body.get("tag_name").and_then(Value::as_str) else {
        println!("No releases found for tidert/tidert");
        return Ok(());
    };
    let latest_ver = if tag.starts_with('v') {
        tag.to_string()
    } else {
        format!("v{tag}")
    };

    if let (Some(cur_t), Some(lat_t)) =
        (parse_semver_tuple(current), parse_semver_tuple(&latest_ver))
    {
        if lat_t <= cur_t {
            println!("tide {current} is up to date");
            return Ok(());
        }
    }

    println!("Update available: {current} -> {latest_ver}");
    if check_only {
        return Ok(());
    }

    let version_dir = latest_ver.trim_start_matches('v');
    let os = go_os_name();
    let arch = go_arch_name();
    let asset_name = format!("tide-{version_dir}-{os}-{arch}.tar.gz");
    let base_dl = format!("https://github.com/tidert/tidert/releases/download/{latest_ver}");
    let download_url = format!("{base_dl}/{asset_name}");

    let tmp_dir = std::env::temp_dir().join(format!("tide-upgrade-{}", std::process::id()));
    std::fs::create_dir_all(&tmp_dir)
        .map_err(|e| format!("creating temp dir {}: {e}", tmp_dir.display()))?;

    println!("Downloading {asset_name}...");
    let archive_bytes = http
        .get(&download_url)
        .send()
        .await
        .map_err(|e| format!("download {asset_name}: {e}"))?
        .error_for_status()
        .map_err(|e| format!("download {asset_name}: {e}"))?
        .bytes()
        .await
        .map_err(|e| format!("reading {asset_name}: {e}"))?;

    let checksum_urls = [
        format!("{base_dl}/checksums-{version_dir}.txt"),
        format!("{base_dl}/checksums.txt"),
        format!("{download_url}.sha256"),
    ];
    let mut manifest_txt = None;
    for cu in &checksum_urls {
        if let Ok(r) = http.get(cu).send().await {
            if r.status().is_success() {
                if let Ok(txt) = r.text().await {
                    manifest_txt = Some(txt);
                    break;
                }
            }
        }
    }
    let Some(manifest) = manifest_txt else {
        let _ = std::fs::remove_dir_all(&tmp_dir);
        return Err("integrity check: could not fetch release checksum manifest".to_string());
    };
    let expected_sha = parse_checksum_for_asset(&manifest, &asset_name)
        .ok_or_else(|| format!("integrity check: no SHA-256 entry for {asset_name}"))?;
    let actual_sha = sha256_hex(&archive_bytes);
    if !actual_sha.eq_ignore_ascii_case(&expected_sha) {
        let _ = std::fs::remove_dir_all(&tmp_dir);
        return Err(format!(
            "integrity check failed for {asset_name}: expected {expected_sha}, got {actual_sha}"
        ));
    }

    let tarball_path = tmp_dir.join(&asset_name);
    std::fs::write(&tarball_path, &archive_bytes)
        .map_err(|e| format!("writing {}: {e}", tarball_path.display()))?;

    let home = std::env::var("HOME")
        .map(PathBuf::from)
        .unwrap_or_else(|_| tide_home_dir());
    let install_root = std::env::var("TIDE_DIR")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .map(PathBuf::from)
        .unwrap_or_else(|| home.join(".local/tide"));
    let ver_dir = install_root.join(version_dir);
    std::fs::create_dir_all(&ver_dir)
        .map_err(|e| format!("creating {}: {e}", ver_dir.display()))?;

    let status = Command::new("tar")
        .args([
            "-xzf",
            &tarball_path.to_string_lossy(),
            "--strip-components=1",
            "-C",
            &ver_dir.to_string_lossy(),
        ])
        .status()
        .map_err(|e| format!("extracting {asset_name}: {e}"))?;
    let _ = std::fs::remove_dir_all(&tmp_dir);
    if !status.success() {
        return Err(format!("tar failed extracting {asset_name}"));
    }

    let current_link = install_root.join("current");
    let _ = std::fs::remove_file(&current_link);
    #[cfg(unix)]
    {
        std::os::unix::fs::symlink(&ver_dir, &current_link)
            .map_err(|e| format!("symlink {}: {e}", current_link.display()))?;
    }

    let bin_dir = std::env::var("TIDE_BIN_DIR")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .map(PathBuf::from)
        .unwrap_or_else(|| home.join(".local/bin"));
    std::fs::create_dir_all(&bin_dir)
        .map_err(|e| format!("creating {}: {e}", bin_dir.display()))?;

    #[cfg(unix)]
    {
        for name in ["tide", "tided", "tide-gateway"] {
            let target = current_link.join(name);
            if target.exists() {
                let dst = bin_dir.join(name);
                let _ = std::fs::remove_file(&dst);
                let _ = std::os::unix::fs::symlink(&target, &dst);
            }
        }
    }

    #[cfg(windows)]
    {
        for name in ["tide.exe", "tided.exe", "tide-gateway.exe"] {
            let target = ver_dir.join(name);
            if target.exists() {
                let _ = std::fs::copy(&target, bin_dir.join(name));
            }
        }
    }

    println!("tide {latest_ver} installed in {}", ver_dir.display());
    println!("Binaries updated.");
    Ok(())
}

fn parse_checksum_for_asset(manifest: &str, asset_name: &str) -> Option<String> {
    let lines: Vec<&str> = manifest
        .lines()
        .map(str::trim)
        .filter(|l| !l.is_empty())
        .collect();
    if lines.len() == 1 {
        let first_tok = lines[0].split_whitespace().next()?;
        if first_tok.len() == 64 && first_tok.chars().all(|c| c.is_ascii_hexdigit()) {
            let rest = lines[0][first_tok.len()..].trim().trim_start_matches('*');
            if rest.is_empty() || rest.ends_with(asset_name) {
                return Some(first_tok.to_lowercase());
            }
        }
    }
    for line in lines {
        let mut parts = line.split_whitespace();
        let hash = parts.next()?;
        let file = parts.next()?.trim_start_matches('*');
        if hash.len() == 64
            && hash.chars().all(|c| c.is_ascii_hexdigit())
            && (file == asset_name || file.ends_with(&format!("/{asset_name}")))
        {
            return Some(hash.to_lowercase());
        }
    }
    None
}

fn execute_key_subcommand(action: KeyCommand, cfg: &ResolvedConfig) -> Result<(), String> {
    match action {
        KeyCommand::Create {
            targets,
            agent,
            origins,
            name,
            config,
            quiet,
        } => {
            let mut all_agents: Vec<String> = Vec::new();
            for item in agent.into_iter().chain(targets.into_iter()) {
                let clean = item.trim().to_string();
                if !clean.is_empty() && !all_agents.contains(&clean) {
                    all_agents.push(clean);
                }
            }
            if all_agents.is_empty() {
                return Err(
                    "key create: specify at least one agent app_id (e.g. `tide key create --agent my-agent`)"
                        .into(),
                );
            }

            let tided_bin = find_tided_binary(Path::new(&cfg.workdir))
                .or_else(|| crate::devstack::find_companion_binary("tided").ok())
                .ok_or_else(|| {
                    "`tided` binary not found in PATH or ~/.local/tide/current".to_string()
                })?;

            let (cfg_path, dev_data_dir): (PathBuf, Option<PathBuf>) = if let Some(explicit_cfg) =
                config
            {
                (explicit_cfg, None)
            } else {
                let dev_candidate = DevPaths::default_root().ok().map(DevPaths::at);
                let use_dev = dev_candidate.as_ref().is_some_and(|dp| {
                    dp.runtime_config().is_file()
                        && (is_tide_dev_runtime_url(&cfg.base_url) || dp.state_file().is_file())
                });
                if let (true, Some(dp)) = (use_dev, dev_candidate) {
                    (dp.runtime_config(), Some(dp.runtime.clone()))
                } else {
                    let managed_cfg = managed_daemon_dir().join("runtime.yaml");
                    let home_cfg = tide_home_dir().join("config.yaml");
                    if managed_cfg.is_file() && !home_cfg.is_file() {
                        (managed_cfg, None)
                    } else if home_cfg.is_file() {
                        (home_cfg, None)
                    } else if managed_cfg.is_file() {
                        (managed_cfg, None)
                    } else {
                        return Err(
                            "runtime config.yaml not found (start `tide dev` first or pass `--config <path>`)"
                                .into(),
                        );
                    }
                }
            };

            let mut cmd_args = vec![
                "-config".to_string(),
                cfg_path.to_string_lossy().to_string(),
                "key".to_string(),
                "create".to_string(),
            ];
            for id in &all_agents {
                cmd_args.push("--agent".to_string());
                cmd_args.push(id.clone());
            }
            for origin in &origins {
                let clean = origin.trim();
                if !clean.is_empty() {
                    cmd_args.push("--origin".to_string());
                    cmd_args.push(clean.to_string());
                }
            }
            if let Some(ref label) = name {
                let clean = label.trim();
                if !clean.is_empty() {
                    cmd_args.push("--name".to_string());
                    cmd_args.push(clean.to_string());
                }
            }

            let mut proc = Command::new(&tided_bin);
            proc.args(&cmd_args)
                .env("TIDE_PUBLIC_API__ENABLED", "true")
                .stdin(std::process::Stdio::null());
            if let Some(data_dir) = dev_data_dir {
                proc.env("TIDE_DATA_DIR", data_dir);
            }
            let out = proc
                .output()
                .map_err(|e| format!("failed running tided key create: {e}"))?;
            if !out.status.success() {
                let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
                return Err(if stderr.is_empty() {
                    format!("tided key create exited with {}", out.status)
                } else {
                    stderr
                });
            }

            let stdout = String::from_utf8_lossy(&out.stdout);
            let raw_key = stdout.lines().next().unwrap_or("").trim();
            if raw_key.is_empty() {
                return Err("tided key create returned an empty key".into());
            }
            if quiet {
                println!("{raw_key}");
            } else {
                print!("{stdout}");
                if !stdout.ends_with('\n') {
                    println!();
                }
            }
            Ok(())
        }
    }
}

fn plural(n: usize, word: &str) -> String {
    if n == 1 {
        format!("1 {word}")
    } else {
        format!("{n} {word}s")
    }
}

fn stack_gateway(
    cfg: &ResolvedConfig,
    explicit: Option<String>,
    manifest: &serde_json::Value,
    env: &str,
) -> Result<(String, String), String> {
    let dev_gateway = (env == "local")
        .then(|| discover_tide_dev_gateway_url_for_runtime(&cfg.base_url))
        .flatten();
    let gateway_url = choose_gateway(explicit, manifest, env, dev_gateway.clone())?;
    let admin_key = std::env::var("TIDE_GATEWAY_ADMIN_KEY")
        .ok()
        .map(|k| k.trim().to_string())
        .filter(|k| !k.is_empty())
        .or_else(|| {
            (dev_gateway.as_deref() == Some(gateway_url.as_str()))
                .then(tide_dev_admin_key)
                .flatten()
        })
        .ok_or_else(|| format!("Set TIDE_GATEWAY_ADMIN_KEY to the admin key of {gateway_url}."))?;
    Ok((gateway_url, admin_key))
}

fn choose_gateway(
    explicit: Option<String>,
    manifest: &serde_json::Value,
    env: &str,
    dev_gateway: Option<String>,
) -> Result<String, String> {
    let clean = |g: &str| g.trim().trim_end_matches('/').to_string();
    let environments = manifest.get("environments").and_then(|e| e.as_object());
    let declared: Vec<String> = environments
        .map(|m| m.keys().cloned().collect())
        .unwrap_or_default();
    let from_project = environments
        .and_then(|m| m.get(env))
        .and_then(|e| e.get("gateway"))
        .and_then(|g| g.as_str())
        .map(clean)
        .filter(|g| !g.is_empty());
    let explicit = explicit.map(|g| clean(&g)).filter(|g| !g.is_empty());
    match (explicit, from_project) {
        (Some(e), Some(p)) if e != p => Err(format!(
            "Two gateways for `{env}`: {e} from --gateway or TIDE_GATEWAY_URL, and {p} from tide.yaml. Remove one of them."
        )),
        (Some(e), _) => Ok(e),
        (None, Some(p)) => Ok(p),
        (None, None) if env == "local" => dev_gateway.ok_or_else(|| {
            "No gateway: start `tide dev`, set environments.local.gateway in tide.yaml, or pass --gateway with TIDE_GATEWAY_ADMIN_KEY set.".to_string()
        }),
        (None, None) => {
            let known = if declared.is_empty() {
                "tide.yaml declares no environment".to_string()
            } else {
                format!("tide.yaml declares: {}", declared.join(", "))
            };
            let mut msg = format!(
                "No gateway for the environment `{env}`: {known}. Set environments.{env}.gateway in tide.yaml, or pass --gateway."
            );
            if let Some(close) = declared.iter().find(|d| close_name(d, env)) {
                msg.push_str(&format!(" Did you mean `{close}`?"));
            }
            Err(msg)
        }
    }
}

fn close_name(a: &str, b: &str) -> bool {
    let (a, b): (Vec<char>, Vec<char>) = (a.chars().collect(), b.chars().collect());
    let mut row: Vec<usize> = (0..=b.len()).collect();
    for i in 1..=a.len() {
        let mut prev = row[0];
        row[0] = i;
        for j in 1..=b.len() {
            let cur = row[j];
            row[j] = (row[j] + 1)
                .min(row[j - 1] + 1)
                .min(prev + usize::from(a[i - 1] != b[j - 1]));
            prev = cur;
        }
    }
    row[b.len()] <= 2
}

struct StackRun {
    gateway_url: String,
    admin_key: String,
    http: reqwest::Client,
    plan: crate::stack::plan::Plan,
}

async fn stack_plan(
    cfg: &ResolvedConfig,
    dir: &Path,
    env: &str,
    gateway: Option<String>,
    force: bool,
) -> Result<StackRun, String> {
    let project = crate::stack::project::load(dir, env)?;
    let (gateway_url, admin_key) = stack_gateway(cfg, gateway, &project.manifest, env)?;
    let http = reqwest::Client::builder()
        .timeout(std::time::Duration::from_secs(30))
        .build()
        .map_err(|e| e.to_string())?;
    let snapshot = crate::stack::fetch_gateway(&http, &gateway_url, &admin_key).await?;
    crate::stack::plan::check_fields(&project, &crate::stack::plan::editable_settings(&snapshot))?;
    let trace = crate::stack::plan::fetch_trace(&http, &gateway_url, &admin_key).await?;
    let plan = crate::stack::plan::build_with(&project, &snapshot, trace.as_ref(), force)?;
    Ok(StackRun {
        gateway_url,
        admin_key,
        http,
        plan,
    })
}

fn refuse_conflicts(plan: &crate::stack::plan::Plan, env: &str) -> Result<(), String> {
    if plan.conflicts.is_empty() {
        return Ok(());
    }
    Err(format!(
        "Not applied: {} changed both in git and in the gateway. Keep the gateway's with `tide export --env {env}`, or git's with --force.",
        plural(plan.conflicts.len(), "object")
    ))
}

fn confirm_apply(
    plan: &crate::stack::plan::Plan,
    gateway_url: &str,
    yes: bool,
) -> Result<(), String> {
    use std::io::{IsTerminal, Write};
    if yes {
        return Ok(());
    }
    if !std::io::stdin().is_terminal() {
        return Err("Not applied: pass --yes to apply without a prompt.".into());
    }
    print!(
        "Apply {} to {gateway_url}? [y/N] ",
        plural(plan.actions.len(), "change")
    );
    let _ = std::io::stdout().flush();
    let mut answer = String::new();
    let _ = std::io::stdin().read_line(&mut answer);
    if matches!(answer.trim(), "y" | "Y" | "yes") {
        Ok(())
    } else {
        Err("Not applied.".into())
    }
}

async fn apply_stack(
    run: &StackRun,
    exec: &crate::stack::plan::Executor<'_>,
    secrets: &crate::stack::project::Secrets,
    revision: &str,
    traced: bool,
    lock: Option<&crate::stack::plan::Lock>,
) -> Result<(), String> {
    let gateway_url = &exec.base;
    let missing = run
        .plan
        .key_vars_needed
        .iter()
        .any(|s| secrets.get(s).is_none());
    if traced && !missing {
        crate::stack::plan::record_intent(&run.plan, exec, revision).await?;
    }
    let total = run.plan.actions.len();
    let mut count = 0;
    let result = crate::stack::plan::apply(&run.plan, exec, secrets, lock, |label| {
        count += 1;
        println!("  done {label}");
    })
    .await;
    match result {
        Ok(n) => {
            println!("Applied {} to {gateway_url}.", plural(n, "change"));
            if traced {
                let recorded =
                    crate::stack::plan::record_trace(&run.plan, exec, revision, total).await?;
                println!(
                    "Recorded what was applied for {}, so the next apply keeps changes made in the gateway.",
                    plural(recorded, "object")
                );
            }
            Ok(())
        }
        Err(e) => {
            if traced && count > 0 {
                if let Err(trace_error) =
                    crate::stack::plan::record_trace(&run.plan, exec, revision, count).await
                {
                    eprintln!("warning: what was applied could not be recorded: {trace_error}");
                }
            }
            if count == 0 {
                return Err(e);
            }
            Err(format!(
                "{e}\nStopped after {count} of {total} changes; run `tide diff` to see what is left."
            ))
        }
    }
}

fn print_stack_plan(gateway_url: &str, env: &str, plan: &crate::stack::plan::Plan) {
    println!("Gateway {gateway_url} (environment `{env}`):");
    match plan.trace {
        crate::stack::plan::TraceState::Unsupported => println!(
            "  This gateway keeps no record of what was applied: a change made in it since then is replaced."
        ),
        crate::stack::plan::TraceState::FirstSync => println!(
            "  First apply to this gateway: the files win; from the next one, changes made in the gateway are kept."
        ),
        crate::stack::plan::TraceState::Used => {}
    }
    if !plan.resumed.is_empty() {
        println!(
            "  An earlier apply stopped before it finished {}; the files win for them.",
            plural(plan.resumed.len(), "object")
        );
    }
    print!("{}", crate::stack::plan::render(plan));
    if !plan.conflicts.is_empty() {
        println!(
            "{} to settle first; {} to make; {} up to date.",
            plural(plan.conflicts.len(), "conflict"),
            plural(plan.actions.len(), "change"),
            plural(plan.unchanged, "object")
        );
    } else if plan.is_empty() {
        println!(
            "Nothing to change; {} up to date.",
            plural(plan.unchanged, "object")
        );
    } else {
        println!(
            "{} to make; {} up to date.",
            plural(plan.actions.len(), "change"),
            plural(plan.unchanged, "object")
        );
    }
    if !plan.key_vars_needed.is_empty() {
        println!(
            "New keys need: {}",
            plan.key_vars_needed
                .iter()
                .cloned()
                .collect::<Vec<_>>()
                .join(", ")
        );
    }
}

#[cfg(test)]
mod gateway_choice_tests {
    use super::*;
    use serde_json::json;

    fn manifest() -> serde_json::Value {
        json!({"environments": {"staging": {"gateway": "https://gw.staging.example.com/"}, "production": {"gateway": "https://gw.example.com"}}})
    }

    #[test]
    fn a_misspelt_environment_never_falls_back_to_a_local_gateway() {
        let err = choose_gateway(
            None,
            &manifest(),
            "stagign",
            Some("http://127.0.0.1:8000".into()),
        )
        .unwrap_err();
        assert!(
            err.contains("`stagign`")
                && err.contains("production, staging")
                && err.contains("Did you mean `staging`?"),
            "{err}"
        );
        let err = choose_gateway(
            None,
            &json!({}),
            "production",
            Some("http://127.0.0.1:8000".into()),
        )
        .unwrap_err();
        assert!(err.contains("declares no environment"), "{err}");
    }

    #[test]
    fn the_gateway_of_an_environment_comes_from_tide_yaml_and_local_from_tide_dev() {
        assert_eq!(
            choose_gateway(None, &manifest(), "staging", None).unwrap(),
            "https://gw.staging.example.com"
        );
        assert_eq!(
            choose_gateway(
                None,
                &manifest(),
                "local",
                Some("http://127.0.0.1:8000".into())
            )
            .unwrap(),
            "http://127.0.0.1:8000"
        );
        assert_eq!(
            choose_gateway(
                Some("https://other.example.com".into()),
                &json!({}),
                "qa",
                None
            )
            .unwrap(),
            "https://other.example.com"
        );
    }

    #[test]
    fn a_gateway_left_in_the_shell_never_overrides_the_one_in_tide_yaml() {
        let err = choose_gateway(
            Some("https://gw.example.com".into()),
            &manifest(),
            "staging",
            None,
        )
        .unwrap_err();
        assert!(err.contains("Two gateways for `staging`"), "{err}");
        assert_eq!(
            choose_gateway(
                Some("https://gw.staging.example.com".into()),
                &manifest(),
                "staging",
                None
            )
            .unwrap(),
            "https://gw.staging.example.com"
        );
    }
}
