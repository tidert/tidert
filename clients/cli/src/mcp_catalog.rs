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
        description: "Tickets, projets, cycles, PRs et roadmap via le serveur MCP officiel Linear.",
        transport: "streamable_http",
        url: "https://mcp.linear.app/mcp",
        command: "",
        args: &[],
        native_connector: true,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::BearerHeader("Authorization"),
        secret_label: "Cle API Linear (lin_api_...)",
        secret_placeholder: "lin_api_...",
    },
    McpCatalogPreset {
        id: "github",
        name: "GitHub",
        category: McpCatalogCategory::Code,
        description: "Depots, Pull Requests, Issues, Actions, branches et revues GitHub.",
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
            "Workers, KV, D1, R2, DNS, Queues et observabilite Cloudflare en OAuth 1-clic.",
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
        description: "Schemas Postgres, migrations SQL, Edge Functions, logs et projets Supabase.",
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
        description: "Specifications produit, pages, bases de donnees et wikis Notion.",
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
        description: "Stacktraces de production, erreurs recentes, releases et alertes Sentry.",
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
        description: "Inspection de maquettes, variables design, composants et frames Figma.",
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
            "Documentation officielle a jour des librairies et frameworks en temps reel (sans cle).",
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
            "Clients, paiements, abonnements, factures, webhooks et remboursements Stripe.",
        transport: "streamable_http",
        url: "https://mcp.stripe.com",
        command: "",
        args: &[],
        native_connector: false,
        supports_oauth: true,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::BearerHeader("Authorization"),
        secret_label: "Cle secrete Stripe (sk_test_... / rk_...)",
        secret_placeholder: "sk_test_... / rk_live_...",
    },
    McpCatalogPreset {
        id: "vercel",
        name: "Vercel",
        category: McpCatalogCategory::Cloud,
        description:
            "Projets, deploiements preview/production, variables d'environnement et logs Vercel.",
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
        description: "Tickets Jira, sprints, tableaux Agile et pages Confluence en OAuth 1-clic.",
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
            "Lecture des canaux, recherche de messages, fils de discussion et envoi Slack.",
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
            "Lecture, recherche, brouillons et envoi d'e-mails Gmail via OAuth Google local.",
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
        description: "Recherche et lecture de fichiers Google Drive, Google Docs et Google Sheets.",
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
        description: "Automatisation navigateur locale, tests E2E, captures et inspection DOM.",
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
            "Inspection des tables, schemas SQL et requetes analytiques PostgreSQL ou Neon.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@modelcontextprotocol/server-postgres"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::ArgAppend,
        secret_label: "URL de connexion PostgreSQL",
        secret_placeholder: "postgresql://user:pass@localhost:5432/mydb",
    },
    McpCatalogPreset {
        id: "mongodb",
        name: "MongoDB / Atlas",
        category: McpCatalogCategory::Data,
        description: "Collections, index, schemas de documents et agregations MongoDB / Atlas.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "mongodb-mcp-server"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::EnvVar("MDB_MCP_CONNECTION_STRING"),
        secret_label: "URI de connexion MongoDB",
        secret_placeholder: "mongodb+srv://user:pass@cluster.mongodb.net/mydb",
    },
    McpCatalogPreset {
        id: "redis",
        name: "Redis / Upstash",
        category: McpCatalogCategory::Data,
        description: "Inspection des cles, TTL, files et structures de cache Redis ou Valkey.",
        transport: "stdio",
        url: "",
        command: "npx",
        args: &["-y", "@modelcontextprotocol/server-redis"],
        native_connector: false,
        supports_oauth: false,
        supports_local_gh_cli: false,
        secret_mode: McpSecretMode::ArgAppend,
        secret_label: "URL Redis",
        secret_placeholder: "redis://localhost:6379",
    },
    McpCatalogPreset {
        id: "gitlab",
        name: "GitLab",
        category: McpCatalogCategory::Code,
        description: "Projets, Merge Requests, pipelines CI/CD et issues GitLab.",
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
        description: "Revue de code approfondie (bugs, securite, regressions, performance)",
        instructions: "Inspecte `git status` et `git diff`, identifie les bugs potentiels, problemes de concurrence, failles de securite et cas limites non couverts, puis propose des correctifs precis avec lignes exactes.",
    },
    StarterSkillTemplate {
        slug: "commit-clean",
        description: "Verifier les diffs, lancer les tests et creer un commit Conventional Commit propre",
        instructions: "Inspecte les changements en cours, verifie la compilation ou les tests rapides pertinents, puis cree un message Conventional Commit clair et concis sans pousser sans confirmation.",
    },
    StarterSkillTemplate {
        slug: "root-cause",
        description: "Diagnostic methodique d'un bug jusqu'a la cause racine avant correction",
        instructions: "Reproduis ou trace le flux exact de l'erreur, isole la cause racine avec preuves dans le code, explique-la clairement en 3 lignes, puis applique le correctif minimal avec un test de non-regression.",
    },
    StarterSkillTemplate {
        slug: "security-audit",
        description: "Audit de securite OWASP, secrets, injections, auth et controle d'acces",
        instructions: "Analyse la surface d'attaque du module cible : authentification, controle d'acces, injections SQL/shell/XSS, gestion des secrets et SSRF. Classe chaque trouvaille par severite avec correctif concret.",
    },
    StarterSkillTemplate {
        slug: "write-tests",
        description: "Generer des tests unitaires et d'integration couvrant les cas nominaux et limites",
        instructions: "Identifie les fonctions modifiees ou critiques, redige des tests deterministes couvrant les cas nominaux, erreurs et cas aux limites en respectant les conventions de test existantes du depot, puis execute-les.",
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
