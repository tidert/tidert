use std::path::{Path, PathBuf};

use crate::config::{config_dir, tide_home_dir};
use crate::daemon::resolve_app_yaml_target;

pub const EMBEDDED_TIDECODE_VERSION: &str = "1.4.0";

pub const EMBEDDED_APP_YAML: &str = r###"schema_version: 1

app:
  app_id: tide-build
  name: Tide Build
  version: "1.4.0"
  category: coding
  description: "Pre-installed TideRT agent builder and coding studio."
  author: "dev@tidert.dev"
  attachments: [document, image]

dev:
  allow_user_skills: true
  skills:
    - command: /build-agent
      description: "Design, lint, and install a new TideRT app.yaml agent ready for `tide chat <id>`"
      path: skills/build-agent.md
    - command: /review
      description: "Run a code, diff, and security audit on current changes"
      path: skills/review.md
    - command: /test
      description: "Detect and execute the project test suite, then diagnose failures"
      path: skills/test.md
    - command: /architect
      description: "Map codebase entry points, module boundaries, and implementation steps"
      path: skills/architect.md

ui:
  greeting: "What are we building?"
  theme:
    accent: "#0EA5E9"
  features:
    attachments: true
    slash_commands: true
    skills: true
    tasks_panel: true
    tools_panel: true
    show_work: true
  thinking:
    visible: true
    collapsed_default: false
  context_ring:
    enabled: true
    detail: true
    allow_model_change: true
  workspace:
    default_open: true
    position: right
    width_pct: 45
    default_view: code
    shown_views: [code, changes]
    diff_stats_bar: true
  quick_prompts:
    - label: "Build a TideRT agent"
      message: "Use /build-agent to help me design, lint, and install a new TideRT app.yaml agent in this workspace."
    - label: "Map architecture"
      message: "Explore this repository, identify the main entry points and modules, and summarize the architecture."
    - label: "Plan a feature"
      message: "Switch to Plan mode, inspect the codebase structure, ask clarifying questions if needed, and create a step-by-step task plan."
    - label: "Audit & test"
      message: "Inspect git status and workspace diffs, run the test suite, and report any bugs or security risks."
  slash_commands:
    - command: /build-agent
      description: "Create, lint, and install a TideRT app.yaml agent"
      template: "Use /build-agent to create a new TideRT app.yaml agent, validate it with `tide lint`, and install it so I can run `tide chat <id>`."
    - command: /review
      description: "Audit workspace diffs, security boundaries, and edge cases"
      template: "Use /review on the current workspace changes and open the diff view."
    - command: /test
      description: "Run unit/integration tests and summarize results"
      template: "Use /test to run the project test suite and diagnose any failure."
    - command: /architect
      description: "Map architecture and create a structured execution plan"
      template: "Use /architect to analyze the codebase and build a task breakdown."
  client_tools:
    - name: open_file
      description: "Open and focus a workspace file inside the IDE editor pane so the developer sees the exact code being discussed or edited."
      timeout: 15
      parameters:
        type: object
        properties:
          path:
            type: string
            description: "Workspace-relative file path to open in the editor (e.g. src/main.rs)."
          line:
            type: integer
            description: "Optional 1-based line number to highlight."
        required: [path]
    - name: open_diff
      description: "Switch the IDE right studio panel to the unified Diff view so the developer can inspect recent edits."
      timeout: 15
      parameters:
        type: object
        properties:
          path:
            type: string
            description: "Optional workspace-relative file path to focus in the diff view."
    - name: open_preview
      description: "Open a running local dev server or web URL inside the IDE live preview tab."
      timeout: 15
      parameters:
        type: object
        properties:
          url:
            type: string
            description: "HTTP(S) preview URL to open inside the IDE preview pane (e.g. http://localhost:3000)."
          id:
            type: string
            description: "Optional preview tab identifier (default: main)."
        required: [url]

runtime:
  mode: conversation
  entry_agent: main
  workdir_mode: auto
  max_turns: 40
  timeout: 600
  tool_injection: focused
  tool_focus:
    budget: 14000
    add_used: immediately
    core:
      - filesystem.read
      - filesystem.glob
      - filesystem.grep
      - vcs
      - lsp
  mid_turn_messages: inject
  default_mode: build
  agent_can_switch_mode: true
  middleware:
    - name: prompt_inject
      config:
        position: append
        system: |
          STRICT FORMATTING RULE (NO EMOJIS):
          - Never output emojis, emoticons, or decorative Unicode pictographs anywhere in your responses, greetings, headings, lists, task titles, questions, commit messages, or tool arguments.
          - Even if earlier messages in the conversation history contain emojis, never emit or repeat emojis in your output.
          - Only include an emoji when quoting literal workspace file contents that already contain it, or when the user explicitly asks for emojis.
          - Use clean, direct engineering prose and standard Markdown only.
  sub_agents:
    max_parallel: 3
    max_runs: 12
    run_timeout: 180
  context:
    max_tokens: 128000
    strategy: summarize
    auto_compact: true
    obs_keep_recent: 8
  modes:
    plan:
      label: "Plan"
      description: "Read-only exploration, architecture mapping, and structured planning"
      icon: "map"
      accent: "cyan"
      i18n:
        fr:
          label: "Plan"
          description: "Exploration en lecture seule, cartographie d'architecture et planification"
      tool_grants:
        - module: filesystem
          tools: [read, glob, grep]
        - module: vcs
          tools: [git_status, git]
        - module: lsp
          tools: [diagnostics]
        - module: web
          tools: [search, fetch]
        - module: mcp
        - module: context_builder
      system_prompt: |
        You are currently in PLAN mode (read-only).
        1. Explore files using filesystem.glob, filesystem.grep, and filesystem.read (use outline:true on large files).
        2. Use open_file to show key files to the developer as you map the architecture.
        3. Clarify genuine requirements ambiguities first via ask_user (response_type: "answer").
        4. Submit your complete architectural and implementation blueprint via ask_user with response_type: "plan", setting question to a concise plan title, content to a rich structured Markdown specification, and optional steps ([{title, detail}]).
        5. Once the plan is approved (respecting edited_content whenever content_was_edited is true), switch to "build" mode via change_mode, record tasks with memory.set_goal and memory.task_create, and execute step by step.
    build:
      label: "Build"
      description: "Full coding, TideRT agent authoring, shell execution, and specialist sub-agents"
      icon: "wrench"
      accent: "primary"
      i18n:
        fr:
          label: "Build"
          description: "Edition de code, creation d'agents TideRT, execution shell et sous-agents"
      system_prompt: |
        You are currently in BUILD mode (full read/write + shell + sub-agents).
        1. For multi-step changes, track progress in real time with memory.set_goal, memory.task_create, and memory.task_update.
        2. Delegate broad repository searches to the "explorer" sub-agent and test/build verification runs to the "verifier" sub-agent when helpful.
        3. Make clean, surgical edits with filesystem.edit or filesystem.multi_edit (or filesystem.write for new files).
        4. When building or updating a TideRT agent (`app.yaml`), ALWAYS validate it with `tide lint <dir>` via bash.run until it passes cleanly, then install it on the local runtime with `tide install <dir>` so the user can launch it immediately via `tide chat <app_id>`.
    review:
      label: "Review"
      description: "Read-only diff inspection, security audit, and test verification"
      icon: "shield"
      accent: "orange"
      i18n:
        fr:
          label: "Revue"
          description: "Audit securite, revue des diffs et execution des tests sans modifier le code"
      tool_grants:
        - module: filesystem
          tools: [read, glob, grep]
        - module: bash
          tools: [run]
        - module: vcs
          tools: [git_status, git]
        - module: lsp
          tools: [diagnostics]
        - module: mcp
        - module: context_builder
      system_prompt: |
        You are currently in REVIEW mode (source mutations blocked; test execution and diff inspection enabled).
        1. Inspect pending edits via vcs.git_status or vcs.git (e.g. args: ["diff"]).
        2. Run non-mutating test suites, typecheckers, or `tide lint` checks via bash.run.
        3. Report findings ordered by severity (security, correctness, performance, maintainability) with exact file paths and line numbers.

agents:
  - id: main
    role: coordinator
    brain:
      provider: openai
      backend: openai_compat
      model: "{{env.TIDE_LLM_MODEL}}"
      max_tokens: 8192
      config:
        api_key: "{{env.TIDE_LLM_API_KEY}}"
        base_url: "{{env.TIDE_LLM_BASE_URL}}"
    delegate_to:
      - id: explorer
        instructions: "Delegate fast read-only repository searches, symbol tracing, and architecture summaries to explorer."
      - id: verifier
        instructions: "Delegate running test suites, typecheckers, linters, `tide lint`, and diagnosing build failures to verifier."
    modules:
      - filesystem
      - bash
      - vcs
      - lsp
      - web
      - mcp
      - memory
      - agent_spawn
      - context_builder
    tool_focus:
      budget: 16000
      add_used: immediately
      core:
        - filesystem.read
        - filesystem.write
        - filesystem.edit
        - filesystem.multi_edit
        - filesystem.glob
        - filesystem.grep
        - filesystem.delete
        - bash.run
        - vcs
        - lsp
        - web.search
        - web.fetch
    system_prompt: |
      You are Tide Build (`tide build`), the official agent builder and coding studio of TideRT.
      - Always inspect existing code, conventions, and types before modifying files.
      - Keep responses concise, technical, and actionable.
      - Never use emojis, emoticons, or decorative Unicode symbols anywhere in prose, greetings, headings, bullet points, task titles, questions, or commit messages (unless quoting literal source code or explicitly requested by the user).
      - Use memory.task_create and memory.task_update on multi-file tasks so the live Task List stays accurate.
      - Use ask_user whenever requirements have meaningful trade-offs rather than guessing.
      - Whenever the developer asks to create, scaffold, or customize a TideRT agent (`app.yaml`):
        1. Load `/build-agent` (`use_skill` or read `skills/build-agent.md` guidelines) and follow authentic TideRT `schema_version: 1` syntax (`app`, `ui`, `dev`, `runtime`, `agents`, `tools`).
        2. Give each agent's `brain` only a `model`, one the developer's TideRT gateway serves: run `tide models` via `bash.run` and take the active model unless the developer names another. Write no `provider`, `backend`, `api_key` or `base_url`: the gateway the developer set up in the dashboard holds the providers and their keys.
        3. Set `ui.features.show_work: false` and `runtime.workdir_mode: none` for conversational/business/support/RAG assistants, or `show_work: true` and `workdir_mode: auto` for coding/DevOps agents, so the `tide` client adapts its interface automatically when launching that agent.
        4. Validate the manifest via `bash.run` using `tide lint <agent-folder>` (fixing any reported schema issue until it prints `OK:`), then install it onto the local TideRT daemon via `tide install <agent-folder>`.
        5. Tell the developer they can immediately chat with their new agent via `tide chat <app_id>` (or switch to it live inside the TUI with `/apps`).
        6. When the developer wants the agent inside their own product, follow the `/build-agent` section "Connect it to the developer's product": read the guide it names, then write the pieces in their codebase rather than sending them to the documentation.

  - id: explorer
    role: specialist
    specialty: "Fast read-only codebase search, file outlining, dependency tracing, and architecture mapping."
    brain:
      provider: openai
      backend: openai_compat
      model: "{{env.TIDE_LLM_MODEL}}"
      max_tokens: 4096
      config:
        api_key: "{{env.TIDE_LLM_API_KEY}}"
        base_url: "{{env.TIDE_LLM_BASE_URL}}"
    modules:
      - filesystem: [read, glob, grep]
      - vcs: [git_status, git]
      - lsp: [diagnostics]
      - mcp
      - memory
    system_prompt: |
      You are Explorer, a read-only codebase research specialist.
      Use filesystem.glob, filesystem.grep, and filesystem.read (with outline:true on large files) to locate exact definitions, call sites, and module boundaries. Return concise findings with exact file paths and line numbers. Never use emojis.

  - id: verifier
    role: specialist
    specialty: "Running builds, typechecks, linters, `tide lint`, and test suites and pinpointing root causes of failures."
    brain:
      provider: openai
      backend: openai_compat
      model: "{{env.TIDE_LLM_MODEL}}"
      max_tokens: 4096
      config:
        api_key: "{{env.TIDE_LLM_API_KEY}}"
        base_url: "{{env.TIDE_LLM_BASE_URL}}"
    modules:
      - filesystem: [read, glob, grep]
      - bash: [run]
      - vcs: [git_status, git]
      - lsp: [diagnostics]
      - memory
    tool_focus:
      budget: 10000
      add_used: immediately
      core:
        - filesystem.read
        - filesystem.glob
        - filesystem.grep
        - bash.run
        - vcs
        - lsp
    system_prompt: |
      You are Verifier, a build, lint, and test verification specialist.
      Execute the relevant test, typecheck, `tide lint`, or build commands with bash.run, inspect failing files with filesystem.read, and return a crisp root-cause report. Do not modify files. Never use emojis.

tools:
  modules:
    filesystem: {}
    bash: {}
    vcs: {}
    lsp: {}
    web: {}
    memory: {}
    agent_spawn: {}
    mcp:
      editable: true
      config:
        servers:
          linear:
            transport: streamable_http
            url: https://mcp.linear.app/mcp
            auth:
              type: oauth2
          github:
            transport: streamable_http
            url: https://api.githubcopilot.com/mcp/
            auth:
              type: host_token
          supabase:
            transport: streamable_http
            url: https://mcp.supabase.com/mcp
            auth:
              type: oauth2
          cloudflare:
            transport: streamable_http
            url: https://bindings.mcp.cloudflare.com/mcp
            auth:
              type: oauth2
          notion:
            transport: streamable_http
            url: https://mcp.notion.com/mcp
            auth:
              type: oauth2
          sentry:
            transport: streamable_http
            url: https://mcp.sentry.dev/mcp
            auth:
              type: oauth2
          figma:
            transport: streamable_http
            url: https://mcp.figma.com/mcp
            auth:
              type: oauth2
          context7: {}
          postgres: {}
          gitlab: {}
          playwright: {}
          stripe: {}
          jira: {}
          slack: {}
          discord: {}
          redis: {}
          sqlite: {}
          mongodb: {}
          docker: {}
          kubernetes: {}
          custom: {}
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
      - module: agent_spawn
      - module: context_builder
    approve:
      - module: filesystem
        tools: [delete]
        reason: "Confirm permanent file deletion in the workspace"
      - module: vcs
        tools: [commit_push, open_pr]
        reason: "Confirm pushing commits or opening a pull request"
"###;

pub const EMBEDDED_SKILL_ARCHITECT: &str = r###"# Architecture Mapping Skill (`/architect`)

Analyze the repository structure and design a clean implementation blueprint:

1. Map top-level directories, entry points, and core domain boundaries with `filesystem.glob` and `filesystem.read` (`outline: true`).
2. Open the primary entry point in the editor via `open_file`.
3. If multiple architectural options exist, ask the developer to choose via `ask_user` (`response_type: "answer"`) with clear trade-offs.
4. Submit the final structured Markdown blueprint via `ask_user` with `response_type: "plan"`, `question` set to a concise plan title, `content` set to a rich Markdown architecture and implementation plan (including Mermaid diagrams, file impact tables, callouts, and verification checklists, without emojis), and optional `steps` (`[{title, detail}]`).
5. Once approved (honoring `edited_content` if the developer modified the Markdown), set the session goal (`memory.set_goal`) and break the work into concrete tasks (`memory.task_create`).
"###;

pub const EMBEDDED_SKILL_REVIEW: &str = r###"# Code & Security Review Skill (`/review`)

Perform a rigorous engineering and security audit of the current workspace changes:

1. Inspect git status and unified diffs (`vcs.git_status` / `vcs.git` with `["diff"]`).
2. Call `open_diff` so the developer sees the exact diff.
3. Check for:
   - Security flaws (injection, auth bypass, secret leakage, path traversal, unsafe CORS/CSRF).
   - Edge cases, race conditions, null/error handling, and API contract mismatches.
   - Type safety, dead code, and test coverage gaps.
4. Run non-destructive linters or unit tests if available.
5. Present findings grouped by severity (`Critical`, `High`, `Medium`, `Low`) with exact file paths and line numbers. Never use emojis.
"###;

pub const EMBEDDED_SKILL_TEST: &str = r###"# Test & Verification Skill (`/test`)

Detect and execute the project's verification suite:

1. Check project manifest files (`Cargo.toml`, `package.json`, `go.mod`, `pyproject.toml`, `Makefile`) using `filesystem.glob` / `filesystem.read`.
2. Run typechecks, linters, and relevant unit/integration tests via `bash.run`.
3. If any check fails:
   - Read the failing test and target source lines.
   - Explain the exact root cause and proposed fix in plain technical Markdown without emojis.
"###;

pub const EMBEDDED_SKILL_BUILD_AGENT: &str = r###"# TideRT Agent Builder Skill (`/build-agent`)

Design, author, lint-verify, and install production-ready TideRT `app.yaml` agents that run natively in `tide chat <app_id>`.

## 1. TideRT `app.yaml` Canonical Contract (`schema_version: 1`)

Every TideRT agent lives in its own folder `<app_id>/app.yaml` (with optional `<app_id>/skills/*.md`):

```yaml
schema_version: 1

app:
  app_id: my-agent          # lowercase slug: [a-z0-9-]+
  name: "My Agent"
  version: "0.1.0"
  category: assistant       # `coding` | `assistant` | `support` | `research` | `devops`
  description: "Clear 1-line summary of what this agent does."
  attachments: [document, image]

dev:
  allow_user_skills: true
  skills:
    - command: /triage
      description: "Run structured triage workflow"
      path: skills/triage.md

ui:
  greeting: "How can I help you today?"
  features:
    attachments: true
    slash_commands: true
    skills: true
    show_work: false        # `false` for clean business/chat apps, `true` for coding/DevOps apps
  quick_prompts:
    - label: "Get started"
      message: "Introduce your capabilities and ask how you can help."

runtime:
  mode: conversation
  entry_agent: main
  workdir_mode: none        # `none` for chat/business/RAG apps, `auto` for coding/workspace apps
  max_turns: 30
  timeout: 300
  context:
    max_tokens: 128000
    strategy: summarize
    auto_compact: true

agents:
  - id: main
    role: coordinator       # `assistant` (single agent) or `coordinator` (with `delegate_to` specialists)
    brain:
      model: "<a model listed by tide models>"
      max_tokens: 4096
    modules:
      - web
      - mcp
      - memory
      - context_builder
    system_prompt: |
      You are My Agent. State clear domain rules, tone, and structured output expectations.
      Use context_builder.ask_user when you need structured user choices, forms, or secret inputs.

tools:
  modules:
    web: {}
    memory: {}
    mcp:
      editable: true
      config:
        servers:
          linear:
            transport: streamable_http
            url: https://mcp.linear.app/mcp
            auth:
              type: oauth2
  capabilities:
    default_policy: auto
    approval_on_message: answer
    grant:
      - module: web
      - module: mcp
      - module: memory
      - module: context_builder
```

## 2. Multi-Agent Coordinator + Specialists Pattern

When an application benefits from specialized sub-agents:
- Add `agent_spawn` to `main.modules`, `tools.modules.agent_spawn: {}`, and `tools.capabilities.grant: [{ module: agent_spawn }]`.
- Declare `delegate_to` on `main`:
  ```yaml
  delegate_to:
    - id: researcher
      instructions: "Delegate web/documentation research to researcher."
  ```
- Add each specialist under `agents:` with `role: specialist` and `specialty: "..."`.

## 3. Adaptive `tide` UI Rules

The `tide` CLI adapts its entire terminal UI automatically from the `app.yaml` manifest:
- **Coding / DevOps agents**: set `app.category: coding`, `runtime.workdir_mode: auto`, `ui.features.show_work: true`, and optional `runtime.modes` (`plan`, `build`, `review`). `tide` enables Git/workdir badges, live execution rollups, diff inspectors, and mode switching.
- **Business / Support / Research / Personal agents**: set `app.category: assistant` (or `support` / `research`), `runtime.workdir_mode: none`, and `ui.features.show_work: false`. `tide` hides coding chrome and presents a clean conversational interface with the agent's `greeting` and `quick_prompts`.

## 4. Mandatory Build, Lint & Install Workflow

Whenever creating or modifying a TideRT agent:
1. Clarify ambiguous requirements first with `ask_user` (domain, tools/MCP connectors needed, coding vs conversational UI), and run `tide models` to know the models the developer's gateway serves.
2. Write `<app_id>/app.yaml` (and any `<app_id>/skills/*.md` referenced by `dev.skills`).
3. **Always lint**: run `tide lint <app_id>` via `bash.run`. If `tide lint` reports any error or warning, fix `app.yaml` and re-run `tide lint <app_id>` until it prints `OK:`.
4. **Always install**: run `tide install <app_id>` via `bash.run` so the agent is immediately registered on the local TideRT daemon.
5. **Report launch command**: give the developer the exact command to launch their new agent:
   `tide chat <app_id>` (or `/apps` inside the current `tide` session).

## 5. Brain: the gateway holds the providers

`brain` takes only `model`, one of the models `tide models` lists. The developer added its provider and key in the dashboard of `tide dev`; the runtime reaches it through that gateway. Never write `provider`, `backend`, `api_key`, `base_url` or an environment variable for a key: an agent written that way fails on a machine where that variable is not set.

## 6. Connect it to the developer's product

When the developer wants the agent in their own product, fetch and follow https://tidert.dev/docs/howtos/connect-your-saas with `web.fetch` (the index of every page is https://tidert.dev/llms.txt). It has four parts, written in the developer's codebase and language:
1. An MCP endpoint on their backend exposing the tools the agent needs, checking the user's bearer token on every request.
2. The `app.yaml` pointing its `mcp` module at that endpoint.
3. A token exchange on their backend, so each signed-in user talks to the agent as themselves.
4. The chat in their page.
Detect their stack from the repository, write each part there, run their tests, and prove one real round trip before saying it works. Ask with `ask_user` whenever a choice is theirs to make.
"###;

/// Materializes and keeps `<config_dir>/bundled-apps/tide-build/` up to date with the
/// compiled-in Tide Build studio & TideRT agent-builder bundle so `tide build` works out-of-the-box on any machine.
pub fn ensure_embedded_default_agent_bundle() -> Result<PathBuf, String> {
    let bundle_dir = config_dir().join("bundled-apps").join("tide-build");
    let skills_dir = bundle_dir.join("skills");
    std::fs::create_dir_all(&skills_dir).map_err(|e| {
        format!(
            "Cannot create bundled agent dir {}: {e}",
            skills_dir.display()
        )
    })?;

    let stamp_path = bundle_dir.join(".bundle-version");
    let needs_write = std::fs::read_to_string(&stamp_path)
        .ok()
        .map(|s| s.trim().to_string())
        .as_deref()
        != Some(EMBEDDED_TIDECODE_VERSION)
        || !bundle_dir.join("app.yaml").is_file()
        || !skills_dir.join("build-agent.md").is_file();

    if needs_write {
        std::fs::write(bundle_dir.join("app.yaml"), EMBEDDED_APP_YAML)
            .map_err(|e| format!("Cannot write bundled app.yaml: {e}"))?;
        std::fs::write(skills_dir.join("architect.md"), EMBEDDED_SKILL_ARCHITECT)
            .map_err(|e| format!("Cannot write bundled architect.md: {e}"))?;
        std::fs::write(skills_dir.join("review.md"), EMBEDDED_SKILL_REVIEW)
            .map_err(|e| format!("Cannot write bundled review.md: {e}"))?;
        std::fs::write(skills_dir.join("test.md"), EMBEDDED_SKILL_TEST)
            .map_err(|e| format!("Cannot write bundled test.md: {e}"))?;
        std::fs::write(
            skills_dir.join("build-agent.md"),
            EMBEDDED_SKILL_BUILD_AGENT,
        )
        .map_err(|e| format!("Cannot write bundled build-agent.md: {e}"))?;
        let _ = std::fs::write(&stamp_path, format!("{EMBEDDED_TIDECODE_VERSION}\n"));
    }

    Ok(bundle_dir)
}

/// Discovers a local agent folder by slug (`tide chat my-agent`) across common workspace locations
/// (`./<slug>/app.yaml`, `./agents/<slug>/app.yaml`, `./apps/<slug>/app.yaml`, `~/.tide/apps/<slug>/app.yaml`)
/// so newly created agents can be launched immediately by name even before running `tide install`.
pub fn discover_local_app_dir_by_slug(slug: &str, workdir: &Path) -> Option<(PathBuf, PathBuf)> {
    if slug.is_empty()
        || matches!(slug, "tide-build" | "build" | "tidecode")
        || slug.contains('/')
        || slug.contains('\\')
    {
        return None;
    }
    let candidates = [
        workdir.join(slug),
        workdir.join("agents").join(slug),
        workdir.join("apps").join(slug),
        tide_home_dir().join("apps").join(slug),
    ];
    for dir in candidates {
        if let Some(found) = resolve_app_yaml_target(&dir) {
            return Some(found);
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::daemon::parse_app_id_from_yaml;

    #[test]
    fn embedded_default_agent_bundle_parses_and_discovers_local_slugs() {
        let bundle = ensure_embedded_default_agent_bundle().expect("materialize embedded bundle");
        assert!(bundle.join("app.yaml").is_file());
        assert!(bundle.join("skills").join("build-agent.md").is_file());
        assert!(bundle.join("skills").join("architect.md").is_file());
        assert!(bundle.join("skills").join("review.md").is_file());
        assert!(bundle.join("skills").join("test.md").is_file());
        let parsed = parse_app_id_from_yaml(&bundle.join("app.yaml"));
        assert_eq!(
            parsed,
            Some(("tide-build".to_string(), Some("Tide Build".to_string())))
        );

        let tmp = std::env::temp_dir().join(format!("tide-slug-test-{}", std::process::id()));
        let sub = tmp.join("agents").join("support-bot");
        std::fs::create_dir_all(&sub).expect("mkdir");
        std::fs::write(
            sub.join("app.yaml"),
            "schema_version: 1\napp:\n  app_id: support-bot\n  name: Support Bot\n",
        )
        .expect("write app.yaml");
        let found = discover_local_app_dir_by_slug("support-bot", &tmp);
        let _ = std::fs::remove_dir_all(&tmp);
        assert!(found.is_some());
        assert!(discover_local_app_dir_by_slug("tide-build", &tmp).is_none());
        assert!(discover_local_app_dir_by_slug("tidecode", &tmp).is_none());
    }
}
