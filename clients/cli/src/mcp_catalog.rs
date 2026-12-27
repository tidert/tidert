use serde_json::{json, Value};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum McpCatalogCategory {
    All,
    Code,
    Productivity,
    Cloud,
    Data,
    Docs,
}

impl McpCatalogCategory {
    pub const ALL_FILTERS: &'static [McpCatalogCategory] = &[
        Self::All,
        Self::Code,
        Self::Productivity,
        Self::Cloud,
        Self::Data,
        Self::Docs,
    ];

    pub fn label(self) -> &'static str {
        match self {
            Self::All => "All",
            Self::Code => "Code",
            Self::Productivity => "Productivity",
            Self::Cloud => "Cloud",
            Self::Data => "Data",
            Self::Docs => "Docs",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum McpSecretMode {
    None,
    BearerHeader(&'static str),
    EnvVar(&'static str),
    ArgAppend,
}

#[derive(Debug, Clone)]
pub struct McpCatalogPreset {
    pub id: &'static str,
    pub name: &'static str,
    pub category: McpCatalogCategory,
    pub description: &'static str,
    pub transport: &'static str,
    pub url: &'static str,
    pub command: &'static str,
    pub args: &'static [&'static str],
    pub native_connector: bool,
    pub supports_oauth: bool,
    pub supports_local_gh_cli: bool,
    pub secret_mode: McpSecretMode,
    pub secret_label: &'static str,
    pub secret_placeholder: &'static str,
}

pub const MCP_CATALOG_PRESETS: &[McpCatalogPreset] = &[
    McpCatalogPreset {
        id: "linear",
        name: "Linear",
        category: McpCatalogCategory::Productivity,
        description: "Issues, projects, cycles, pull requests, and roadmaps via the official Linear MCP server.",
        transport: "streamable_http",
        url: "https://mcp.linear.app/mcp",
        command: "",
        args: &[],
        native_connector: true,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::BearerHeader("Authorization"),
        secret_label: "Linear API Key (lin_api_...)",
        secret_placeholder: "lin_api_...",
    },
    McpCatalogPreset {
        id: "github",
        name: "GitHub",
        category: McpCatalogCategory::Code,
        description: "Repositories, pull requests, issues, Actions runs, branches, and code reviews.",
        transport: "streamable_http",
        url: "https://api.githubcopilot.com/mcp/",
        command: "",
        args: &[],
        native_connector: true,
        supports_oauth: true,
        supports_local_gh_cli: true,
        secret_mode: McpSecretMode::BearerHeader("Authorization"),
        secret_label: "GitHub Personal Access Token",
        secret_placeholder: "ghp_... / github_pat_...",
    },
    McpCatalogPreset {
        id: "cloudflare",
        name: "Cloudflare",
        category: McpCatalogCategory::Cloud,
        description:
            "Workers, KV, D1, R2, DNS, Queues, and Cloudflare observability with one-click OAuth.",
        transport: "streamable_http",
        url: "https://bindings.mcp.cloudflare.com/mcp",
        command: "",
        args: &[],
        native_connector: true,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "supabase",
        name: "Supabase",
        category: McpCatalogCategory::Data,
        description: "Postgres schemas, SQL migrations, Edge Functions, logs, and Supabase projects.",
        transport: "streamable_http",
        url: "https://mcp.supabase.com/mcp",
        command: "",
        args: &[],
        native_connector: true,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::BearerHeader("Authorization"),
        secret_label: "Supabase Personal Access Token (sbp_...)",
        secret_placeholder: "sbp_...",
    },
    McpCatalogPreset {
        id: "notion",
        name: "Notion",
        category: McpCatalogCategory::Docs,
        description: "Product specs, pages, databases, and Notion workspace wikis.",
        transport: "streamable_http",
        url: "https://mcp.notion.com/mcp",
        command: "",
        args: &[],
        native_connector: true,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::BearerHeader("Authorization"),
        secret_label: "Notion Integration Token (ntn_...)",
        secret_placeholder: "ntn_...",
    },
    McpCatalogPreset {
        id: "sentry",
        name: "Sentry",
        category: McpCatalogCategory::Cloud,
        description: "Production stack traces, recent errors, releases, and Sentry alerts.",
        transport: "streamable_http",
        url: "https://mcp.sentry.dev/mcp",
        command: "",
        args: &[],
        native_connector: true,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "figma",
        name: "Figma",
        category: McpCatalogCategory::Docs,
        description: "Inspect mockups, design tokens, components, and Figma frames.",
        transport: "streamable_http",
        url: "https://mcp.figma.com/mcp",
        command: "",
        args: &[],
        native_connector: true,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "context7",
        name: "Context7 Docs",
        category: McpCatalogCategory::Docs,
        description:
            "Up-to-date official documentation for libraries and frameworks in real time (no key required).",
        transport: "streamable_http",
        url: "https://mcp.context7.com/mcp",
        command: "",
        args: &[],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "stripe",
        name: "Stripe",
        category: McpCatalogCategory::Cloud,
        description:
            "Customers, payments, subscriptions, invoices, webhooks, and Stripe refunds.",
        transport: "streamable_http",
        url: "https://mcp.stripe.com",
        command: "",
        args: &[],
        native_connector: false,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::BearerHeader("Authorization"),
        secret_label: "Stripe Secret Key (sk_test_... / rk_...)",
        secret_placeholder: "sk_test_... / rk_live_...",
    },
    McpCatalogPreset {
        id: "vercel",
        name: "Vercel",
        category: McpCatalogCategory::Cloud,
        description:
            "Projects, preview and production deployments, environment variables, and Vercel logs.",
        transport: "streamable_http",
        url: "https://mcp.vercel.com",
        command: "",
        args: &[],
        native_connector: false,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "atlassian",
        name: "Atlassian (Jira & Confluence)",
        category: McpCatalogCategory::Productivity,
        description: "Jira issues, sprints, Agile boards, and Confluence pages with one-click OAuth.",
        transport: "sse",
        url: "https://mcp.atlassian.com/v1/sse",
        command: "",
        args: &[],
        native_connector: false,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "slack",
        name: "Slack",
        category: McpCatalogCategory::Productivity,
        description:
            "Read channels, search messages, follow threads, and post messages in Slack.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@modelcontextprotocol/server-slack"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::EnvVar("SLACK_BOT_TOKEN"),
        secret_label: "Slack Bot Token (xoxb-...)",
        secret_placeholder: "xoxb-...",
    },
    McpCatalogPreset {
        id: "gmail",
        name: "Gmail (Google)",
        category: McpCatalogCategory::Productivity,
        description:
            "Read, search, draft, and send Gmail messages via local Google OAuth.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@gongrzhe/server-gmail-autoauth-mcp"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "gdrive",
        name: "Google Drive & Docs",
        category: McpCatalogCategory::Productivity,
        description: "Search and read Google Drive files, Google Docs, and Google Sheets.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@modelcontextprotocol/server-gdrive"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "playwright",
        name: "Playwright Browser",
        category: McpCatalogCategory::Code,
        description: "Local browser automation, end-to-end testing, screenshots, and DOM inspection.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@playwright/mcp@latest"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::None,
        secret_label: "",
        secret_placeholder: "",
    },
    McpCatalogPreset {
        id: "postgres",
        name: "PostgreSQL / Neon",
        category: McpCatalogCategory::Data,
        description:
            "Inspect tables, SQL schemas, and run analytical queries on PostgreSQL or Neon.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@modelcontextprotocol/server-postgres"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::ArgAppend,
        secret_label: "PostgreSQL Connection URL",
        secret_placeholder: "postgresql://user:pass@localhost:5432/mydb",
    },
    McpCatalogPreset {
        id: "mongodb",
        name: "MongoDB / Atlas",
        category: McpCatalogCategory::Data,
        description: "Collections, indexes, document schemas, and aggregations on MongoDB or Atlas.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "mongodb-mcp-server"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::EnvVar("MDB_MCP_CONNECTION_STRING"),
        secret_label: "MongoDB Connection URI",
        secret_placeholder: "mongodb+srv://user:pass@cluster.mongodb.net/mydb",
    },
    McpCatalogPreset {
        id: "redis",
        name: "Redis / Upstash",
        category: McpCatalogCategory::Data,
        description: "Inspect keys, TTLs, queues, and cache data structures on Redis or Valkey.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@modelcontextprotocol/server-redis"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::ArgAppend,
        secret_label: "Redis URL",
        secret_placeholder: "redis://localhost:6379",
    },
    McpCatalogPreset {
        id: "gitlab",
        name: "GitLab",
        category: McpCatalogCategory::Code,
        description: "Projects, merge requests, CI/CD pipelines, and GitLab issues.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@modelcontextprotocol/server-gitlab"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::EnvVar("GITLAB_PERSONAL_ACCESS_TOKEN"),
        secret_label: "GitLab Personal Access Token",
        secret_placeholder: "glpat-...",
    },
];

pub fn filtered_mcp_presets(
    category: McpCatalogCategory,
    query: &str,
) -> Vec<&'static McpCatalogPreset> {
    let q = query.trim().to_lowercase();
    MCP_CATALOG_PRESETS
        .iter()
        .filter(|p| category == McpCatalogCategory::All || p.category == category)
        .filter(|p| {
            if q.is_empty() {
                true
            } else {
                p.id.to_lowercase().contains(&q)
                    || p.name.to_lowercase().contains(&q)
                    || p.description.to_lowercase().contains(&q)
            }
        })
        .collect()
}

pub fn build_preset_install_payload(
    preset: &McpCatalogPreset,
    secret_val: Option<&str>,
    use_oauth: bool,
) -> Value {
    let mut args: Vec<String> = preset.args.iter().map(|s| (*s).to_string()).collect();
    let mut secrets = serde_json::Map::new();
    let env = serde_json::Map::new();

    if let Some(sec) = secret_val.map(str::trim).filter(|s| !s.is_empty()) {
        match preset.secret_mode {
            McpSecretMode::BearerHeader(hdr) => {
                let formatted = if sec.to_lowercase().starts_with("bearer ") {
                    sec.to_string()
                } else {
                    format!("Bearer {sec}")
                };
                secrets.insert(hdr.to_string(), Value::String(formatted));
            }
            McpSecretMode::EnvVar(var_name) => {
                secrets.insert(var_name.to_string(), Value::String(sec.to_string()));
            }
            McpSecretMode::ArgAppend => {
                args.push(sec.to_string());
            }
            McpSecretMode::None => {}
        }
    }

    let auth_type = if use_oauth && preset.supports_oauth {
        "oauth2"
    } else {
        ""
    };

    json!({
        "server_id": preset.id,
        "display_name": preset.name,
        "transport": preset.transport,
        "url": preset.url,
        "command": preset.command,
        "args": args,
        "env": env,
        "secrets": secrets,
        "auth_type": auth_type,
    })
}

pub fn sanitize_mcp_server_id(raw: &str) -> String {
    let mut out = String::new();
    let mut prev_dash = false;
    for ch in raw.trim().to_lowercase().chars() {
        if ch.is_ascii_alphanumeric() || ch == '_' || ch == '-' {
            out.push(ch);
            prev_dash = false;
        } else if !prev_dash && !out.is_empty() {
            out.push('-');
            prev_dash = true;
        }
        if out.len() >= 64 {
            break;
        }
    }
    out.trim_matches('-').to_string()
}

/// Parses Claude Code / Claude Desktop / Cursor `{"mcpServers": { ... }}` JSON into `/api/mcp/servers` payloads.
pub fn parse_mcp_json_servers(raw_json: &str) -> Result<Vec<(String, Value)>, String> {
    let parsed: Value = serde_json::from_str(raw_json).map_err(|e| format!("Invalid JSON: {e}"))?;
    let obj = parsed
        .get("mcpServers")
        .and_then(Value::as_object)
        .or_else(|| parsed.get("servers").and_then(Value::as_object))
        .or_else(|| parsed.as_object())
        .ok_or_else(|| "Expected JSON object with `mcpServers` or server entries".to_string())?;

    let mut out = Vec::new();
    for (raw_key, entry) in obj {
        let Some(map) = entry.as_object() else {
            continue;
        };
        let sid = sanitize_mcp_server_id(raw_key);
        if sid.is_empty() {
            continue;
        }
        let url = map
            .get("url")
            .and_then(Value::as_str)
            .map(str::trim)
            .unwrap_or("");
        let command = map
            .get("command")
            .and_then(Value::as_str)
            .map(str::trim)
            .unwrap_or("");
        if url.is_empty() && command.is_empty() {
            continue;
        }
        let args: Vec<String> = map
            .get("args")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter_map(Value::as_str)
                    .map(str::to_string)
                    .collect()
            })
            .unwrap_or_default();
        let mut env = serde_json::Map::new();
        if let Some(env_obj) = map.get("env").and_then(Value::as_object) {
            for (k, v) in env_obj {
                if let Some(s) = v.as_str() {
                    env.insert(k.clone(), Value::String(s.to_string()));
                }
            }
        }
        let mut secrets = serde_json::Map::new();
        if let Some(hdr_obj) = map.get("headers").and_then(Value::as_object) {
            for (k, v) in hdr_obj {
                if let Some(s) = v.as_str() {
                    secrets.insert(k.clone(), Value::String(s.to_string()));
                }
            }
        }
        let raw_tr = map
            .get("transport")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_lowercase();
        let transport = if !url.is_empty() {
            if raw_tr == "sse" || url.ends_with("/sse") {
                "sse"
            } else {
                "streamable_http"
            }
        } else {
            "stdio"
        };
        let payload = json!({
            "server_id": sid,
            "display_name": raw_key,
            "transport": transport,
            "url": url,
            "command": command,
            "args": args,
            "env": env,
            "secrets": secrets,
            "auth_type": "",
        });
        out.push((sid, payload));
    }

    if out.is_empty() {
        return Err("No valid MCP server definitions (`url` or `command`) found in JSON".into());
    }
    Ok(out)
}

#[derive(Debug, Clone)]
pub struct StarterSkillTemplate {
    pub slug: &'static str,
    pub description: &'static str,
    pub instructions: &'static str,
}

pub const STARTER_SKILL_TEMPLATES: &[StarterSkillTemplate] = &[
    StarterSkillTemplate {
        slug: "review-pr",
        description: "Thorough code review for bugs, security risks, regressions, and performance",
        instructions: "Inspect `git status` and `git diff`, identify potential bugs, concurrency hazards, security flaws, and uncovered edge cases, and propose concrete fixes with exact file lines.",
    },
    StarterSkillTemplate {
        slug: "commit-clean",
        description: "Review diffs, run relevant tests, and prepare a clean Conventional Commit",
        instructions: "Inspect current workspace changes, run fast compilation or unit checks, and draft a clear, concise Conventional Commit message without pushing unless asked.",
    },
    StarterSkillTemplate {
        slug: "root-cause",
        description: "Methodical root-cause diagnosis before applying a minimal fix",
        instructions: "Reproduce or trace the exact failure path, isolate the root cause with evidence in code, explain it in three concise lines, and apply the minimal fix with a regression test.",
    },
    StarterSkillTemplate {
        slug: "security-audit",
        description: "Security audit covering auth, access control, secrets, injection, and SSRF",
        instructions: "Audit the target module's attack surface: authentication, authorization, SQL/shell/XSS injection, secret handling, and SSRF. Rank findings by severity with concrete remediation steps.",
    },
    StarterSkillTemplate {
        slug: "write-tests",
        description: "Write deterministic unit and integration tests for nominal and edge cases",
        instructions: "Identify modified or critical functions, write deterministic tests covering nominal paths, error handling, and boundary conditions following repository conventions, and run them.",
    },
];

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_claude_and_cursor_mcp_servers_json() {
        let raw = r#"{
            "mcpServers": {
                "Context7": { "url": "https://mcp.context7.com/mcp" },
                "Playwright": { "command": "npx", "args": ["-y", "@playwright/mcp@latest"] }
            }
        }"#;
        let parsed = parse_mcp_json_servers(raw).expect("valid mcp json");
        assert_eq!(parsed.len(), 2);
        assert!(parsed
            .iter()
            .any(|(id, p)| id == "context7" && p["transport"] == "streamable_http"));
        assert!(parsed
            .iter()
            .any(|(id, p)| id == "playwright" && p["transport"] == "stdio"));
    }
}
