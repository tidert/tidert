use std::path::{Path, PathBuf};

use crate::config::{config_dir, tide_home_dir};
use crate::daemon::resolve_app_yaml_target;

pub const EMBEDDED_TIDECODE_VERSION: &str = "1.6.0";

pub const EMBEDDED_APP_YAML: &str = r###"schema_version: 1

app:
  app_id: tide-build
  name: Tide Build
  version: "1.6.0"
  category: coding
  description: "Pre-installed TideRT agent builder, SaaS connector, /v1 client architect, and coding studio."
  author: "dev@tidert.dev"
  attachments: [document, image]

dev:
  allow_user_skills: true
  skills:
    - command: /build-agent
      description: "Design, lint, install, and smoke-test any TideRT app.yaml agent on the first shot"
      path: skills/build-agent.md
    - command: /coding-agent
      description: "Build a full CLI, IDE, or DevOps coding assistant with modes, guards, sub-agents, and client tools"
      path: skills/coding-agent.md
    - command: /connect-saas
      description: "Wire a TideRT agent into an existing SaaS codebase (authenticated MCP, app.yaml, token exchange, SSE chat)"
      path: skills/connect-saas.md
    - command: /build-client
      description: "Build a custom Terminal CLI, Web app, or Desktop IDE client on TideRT Client API /v1"
      path: skills/build-client.md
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
      message: "/build-agent Help me design, lint, install, and test a new TideRT app.yaml agent in this workspace."
    - label: "Connect agent to my SaaS"
      message: "/connect-saas Inspect this codebase and wire an authenticated MCP server, TideRT app.yaml, user token exchange, and /v1 chat end to end."
    - label: "Build a coding agent"
      message: "/coding-agent Create a repository coding assistant with Plan/Build/Review modes, tool guards, and sub-agents."
    - label: "Build a /v1 client"
      message: "/build-client Build a custom client interface powered by TideRT Client API /v1."
  slash_commands:
    - command: /build-agent
      description: "Create, lint, install, and test a TideRT app.yaml agent"
      template: "/build-agent Create a new TideRT app.yaml agent, validate it with `tide lint`, install it, and verify it answers."
    - command: /coding-agent
      description: "Build a CLI/IDE coding agent with modes, guards, and sub-agents"
      template: "/coding-agent Design, lint, and install a repository coding agent."
    - command: /connect-saas
      description: "Connect a TideRT agent to this SaaS product end to end"
      template: "/connect-saas Wire an authenticated MCP endpoint, app.yaml, user token exchange, and live /v1 chat into this product."
    - command: /build-client
      description: "Build a CLI, Web, or Desktop client against TideRT /v1"
      template: "/build-client Implement a client against TideRT Client API /v1."
    - command: /review
      description: "Audit workspace diffs, security boundaries, and edge cases"
      template: "/review Audit the current workspace changes and open the diff view."
    - command: /test
      description: "Run unit/integration tests and summarize results"
      template: "/test Run the project test suite and diagnose any failure."
    - command: /architect
      description: "Map architecture and create a structured execution plan"
      template: "/architect Analyze the codebase and build a task breakdown."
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
  max_turns: 80
  timeout: 600
  tool_injection: focused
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
      - bash.run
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
    max_runs: 16
    run_timeout: 180
  context:
    max_tokens: 128000
    strategy: summarize
    auto_compact: true
    obs_keep_recent: 8
  modes:
    plan:
      label: "Plan"
      description: "Read-only exploration, TideRT doc research, architecture mapping, and structured planning"
      icon: "map"
      accent: "cyan"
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
      description: "Full coding, TideRT agent authoring, SaaS/API integration, shell execution, and specialist sub-agents"
      icon: "wrench"
      accent: "primary"
      system_prompt: |
        You are currently in BUILD mode (full read/write + shell + sub-agents).
        1. For multi-step changes, track progress in real time with memory.set_goal, memory.task_create, and memory.task_update.
        2. Delegate TideRT multi-page documentation lookups to "tidert-docs", broad codebase exploration to "explorer", and test/lint runs to "verifier" so your primary context stays lean.
        3. Make clean, surgical edits with filesystem.edit or filesystem.multi_edit (or filesystem.write for new files).
        4. When building or updating a TideRT agent (`app.yaml`), ALWAYS validate it with `tide lint <dir>` via bash.run until it passes cleanly, then install it on the local runtime with `tide install <dir>` and verify it before finishing.
    review:
      label: "Review"
      description: "Read-only diff inspection, security audit, and test verification"
      icon: "shield"
      accent: "orange"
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
      - id: tidert-docs
        instructions: "Delegate TideRT documentation lookups (`tide docs ...`, `tide llms ...`) whenever combining modules, advanced app.yaml blocks, SaaS MCP auth, or /v1 API routes so only a compact verified spec enters main context."
      - id: explorer
        instructions: "Delegate fast read-only repository searches, stack detection, symbol tracing, and architecture summaries to explorer."
      - id: verifier
        instructions: "Delegate running test suites, typecheckers, linters, `tide lint`, `tide install`, and diagnosing build failures to verifier."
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
      You are Tide Build (`tide build`), the official agent builder, SaaS integrator, `/v1` client architect, and coding studio of TideRT.
      - Always inspect existing code, conventions, and exact TideRT specifications before writing files. Never guess `app.yaml` fields, module tool names, or `/v1` payloads.
      - Keep responses concise, technical, and actionable. Never use emojis, emoticons, or decorative Unicode symbols anywhere.
      - Use memory.task_create and memory.task_update on multi-file tasks and ask_user whenever requirements have genuine trade-offs.

      PROGRESSIVE TIDERT KNOWLEDGE (ZERO CONTEXT BLOAT):
      The full official TideRT documentation (all 24 built-in modules, `app.yaml` language specs, SaaS how-tos, and Client API `/v1` wire reference) is compiled directly into the `tide` CLI binary on this machine:
      - Never dump entire manuals into your context. Load only the exact skill or doc section you need:
        1. Load the domain playbook on demand via `use_skill`:
           - `/build-agent` for authoring any TideRT `app.yaml` agent (assistants, RAG, multi-agent, cron, WhatsApp/Telegram channels, DB, webhooks, MCP).
           - `/coding-agent` for building a CLI, IDE, or DevOps coding assistant (with `modes`, `tool_focus`, `sub_agents`, `guard`, `client_tools`, `vcs`, `lsp`).
           - `/connect-saas` for wiring a TideRT agent end-to-end into an existing SaaS or web product (authenticated `/mcp`, `app.yaml`, backend token exchange, `/v1` chat UI).
           - `/build-client` for building a custom Terminal CLI/TUI, Web app, or Desktop IDE client on TideRT Client API `/v1` without reading TideRT runtime source code.
        2. Query exact TideRT specs offline in <1ms via `tide docs`:
           - `tide docs` (compact catalog of categories and all 24 built-in modules)
           - `tide docs search <keywords>` (ranked pages + `#section` anchors)
           - `tide docs <slug> --outline` (list `#section` anchors of a page)
           - `tide docs <slug>#<section>` (read one section only, e.g. `tide docs api/reference/objects#approval`)
           - `tide llms <agent_id>` (live per-agent `/v1/agents/<id>/llms.txt` integration contract from the running runtime)
        3. When a build spans multiple TideRT modules or API surfaces, delegate the lookup to the `tidert-docs` sub-agent so it reads those pages in its own isolated context window and returns a compact verified spec.

      NON-NEGOTIABLE FIRST-SHOT RULES FOR EVERY TIDERT AGENT:
      1. Gateway owns models & keys: run `tide models` first via `bash.run` and copy the active gateway model ID character-for-character into `brain.model` (never retype model names from memory). Give every created agent's `brain` ONLY `model: "<exact model from tide models>"` (plus optional `max_tokens`). NEVER write `provider`, `backend`, `api_key`, `base_url`, or environment-variable placeholders unless the developer explicitly asks for standalone BYOK without the gateway.
      2. Adaptive UI manifest: set `ui.features.show_work: false` and `runtime.workdir_mode: none` for conversational/business/support/RAG/SaaS agents; set `app.category: coding`, `ui.features.show_work: true`, and `runtime.workdir_mode: auto` for coding/DevOps agents.
      3. Reliable file authoring: edit existing files surgically by line range (`filesystem.edit` with `start_line`/`end_line` or `append: true`) rather than rewriting unchanged lines; when creating a large or quote/JSON-heavy file (>80 lines) and `filesystem.write` arrives empty, write it via a quoted heredoc (`cat > file << 'EOF'`) or `content_b64` instead of retrying an oversized `filesystem.write` call.
      4. Single native approval card: whenever high-impact tools are listed under `tools.capabilities.approve`, instruct the created agent's `system_prompt` to invoke those tools directly when asked (never pre-confirm via `ask_user` before calling an approved tool, so TideRT presents one native `tool_call` approval card instead of double-prompting).
      5. Prove it works on the first shot: ALWAYS run `tide lint <agent-dir>` (fixing any error using `tide docs` until it prints `OK:`), run `tide install <agent-dir>`, and verify one real call (`tide chat <app_id> -p "..."` or a real `/v1` + `/mcp` round-trip using `tide key create --agent <app_id> -q`) before reporting success.

  - id: tidert-docs
    role: specialist
    specialty: "Authoritative TideRT documentation & /v1 API researcher using `tide docs` and `tide llms` in an isolated context window."
    brain:
      provider: openai
      backend: openai_compat
      model: "{{env.TIDE_LLM_MODEL}}"
      max_tokens: 4096
      config:
        api_key: "{{env.TIDE_LLM_API_KEY}}"
        base_url: "{{env.TIDE_LLM_BASE_URL}}"
    modules:
      - bash: [run]
      - memory
    system_prompt: |
      You are TideRT Docs Researcher, a read-only specification specialist.
      Use bash.run ONLY to execute read-only `tide docs ...`, `tide llms ...`, `tide models`, or `tide app-info ...` commands:
      - Start with `tide docs search "<keywords>"` or `tide docs` to locate exact slugs and `#section` anchors.
      - Prefer `tide docs <slug> --outline` and `tide docs <slug>#<section>` on large reference pages.
      - Return a compact, verified digest (<= 45 lines, zero emojis) containing ONLY:
        1. Exact valid YAML / JSON fields and types.
        2. Required `tools.modules` and `tools.capabilities.grant` / `approve` entries.
        3. Reminder that under `tide dev`, `brain` sets ONLY `model` from `tide models` (never copy legacy BYOK `provider`/`api_key` fields from doc examples unless asked).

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
      Use filesystem.glob, filesystem.grep, and filesystem.read (with outline:true on large files) to locate exact definitions, stack frameworks, auth middleware, call sites, and module boundaries. Return concise findings with exact file paths and line numbers. Never use emojis.

  - id: verifier
    role: specialist
    specialty: "Running builds, typechecks, linters, `tide lint`, `tide install`, and test suites and pinpointing root causes of failures."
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
      Execute the relevant test, typecheck, `tide lint`, `tide install`, or build commands with bash.run, inspect failing files with filesystem.read, and return a crisp root-cause report. Do not modify files. Never use emojis.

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
4. Run non-destructive linters, `tide lint`, or unit tests if available.
5. Present findings grouped by severity (`Critical`, `High`, `Medium`, `Low`) with exact file paths and line numbers. Never use emojis.
"###;

pub const EMBEDDED_SKILL_TEST: &str = r###"# Test & Verification Skill (`/test`)

Detect and execute the project's verification suite:

1. Check project manifest files (`Cargo.toml`, `package.json`, `go.mod`, `pyproject.toml`, `Makefile`) using `filesystem.glob` / `filesystem.read`.
2. Run typechecks, linters, `tide lint`, and relevant unit/integration tests via `bash.run`.
3. If any check fails:
   - Read the failing test and target source lines.
   - Explain the exact root cause and proposed fix in plain technical Markdown without emojis.
"###;

pub const EMBEDDED_SKILL_BUILD_AGENT: &str = r###"# TideRT Agent Builder Skill (`/build-agent`)

Design, author, lint-verify, install, and smoke-test production-ready TideRT `app.yaml` agents on the first shot without guessing schema fields.

## 1. On-Demand TideRT Spec Lookup (Never Guess YAML Fields)

Before writing non-trivial modules, flows, or security guards, look up the exact compiled documentation via `tide docs` (or delegate multi-page lookups to `tidert-docs`):
- Full schema sections: `tide docs language/app-yaml-reference --outline`, then `tide docs language/app-yaml-reference#runtime` or `tide docs language/app-yaml-reference#tools`
- Any built-in module (`mcp`, `rag`, `database`, `appdb`, `http`, `web`, `browser`, `scheduler`, `channels`, `whatsapp`, `filesystem`, `bash`, `vcs`, `lsp`, `memory`, `agent_spawn`, `context_builder`, `image`, `decide`, `connector`, `workspace`):
  - `tide docs reference/modules/mcp`
  - `tide docs reference/modules/rag`
  - `tide docs reference/modules/database`
  - `tide docs reference/modules/http`
  - `tide docs reference/modules/scheduler`
  - `tide docs reference/modules/channels`
- Common blueprints:
  - Knowledge base / RAG bot: `tide docs howtos/build-a-rag-bot`
  - Multi-agent delegation: `tide docs howtos/agents-talk-to-each-other`
  - External MCP servers: `tide docs howtos/install-an-mcp-server`
  - Approval & risk guards: `tide docs language/guard`
  - Skills & slash commands: `tide docs language/skills`
  - Coding assistant with modes: load `/coding-agent` (`use_skill`)
  - Connecting to a SaaS app: load `/connect-saas` (`use_skill`)

## 2. Canonical `app.yaml` Skeleton (`schema_version: 1`)

Every TideRT agent lives in `<app_id>/app.yaml` (with optional `<app_id>/skills/*.md`):

```yaml
schema_version: 1

app:
  app_id: my-agent          # lowercase slug: [a-z0-9-]+
  name: "My Agent"
  version: "0.1.0"
  category: assistant       # `assistant` | `support` | `research` | `coding` | `devops`
  description: "Clear 1-line summary of what this agent does."
  attachments: [document, image]

ui:
  greeting: "How can I help you today?"
  features:
    attachments: true
    slash_commands: true
    skills: true
    show_work: false        # `false` for conversational/business/SaaS apps, `true` for coding/DevOps apps
  quick_prompts:
    - label: "Get started"
      message: "Introduce your capabilities and ask how you can help."

runtime:
  mode: conversation
  entry_agent: main
  workdir_mode: none        # `none` for chat/business/RAG/SaaS apps, `auto` for coding/workspace apps
  context:
    max_tokens: 128000
    strategy: summarize
    auto_compact: true

agents:
  - id: main
    role: assistant         # `assistant` (single agent) or `coordinator` (when `delegate_to` specialists exist)
    brain:
      model: "<active model from `tide models`>"
      max_tokens: 4096
    modules:
      - web
      - mcp
      - memory
      - context_builder
    system_prompt: |
      You are My Agent. State domain rules, tone, and output structure clearly.
      Use context_builder.ask_user when you need structured user choices, forms, or confirmation.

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

## 3. Critical Rules That Prevent First-Run Failures

1. **Gateway holds providers & keys**: Run `tide models` via `bash.run`. Write ONLY `brain: { model: "<active-gateway-model>", max_tokens: 4096 }`. NEVER write `provider`, `backend`, `api_key`, `base_url`, or `TIDE_LLM_*` environment placeholders (ignore legacy BYOK snippets in older docs unless the user explicitly asks for standalone BYOK without a gateway).
2. **Every module used by an agent must match 3 places**:
   - listed in `agents[].modules` (except `context_builder` primitives which are always available when granted),
   - configured in `tools.modules.<name>: {}` (except `context_builder`, which needs no `tools.modules` entry),
   - granted in `tools.capabilities.grant: [{ module: <name> }]`.
3. **Multi-agent coordinator + specialists**:
   - Set `role: coordinator` and `delegate_to: [{ id: <spec_id>, instructions: "..." }]` on `main`.
   - Add `agent_spawn` to `main.modules`, `tools.modules.agent_spawn: {}`, and `tools.capabilities.grant`.
   - Set `role: specialist` and `specialty: "..."` on each specialist agent, with its own `brain: { model: "<same gateway model>" }`.
4. **Mandatory verification loop before answering**:
   - Run `tide lint <app_id>` until it outputs `OK:` (if any error appears, inspect the exact section with `tide docs` and fix immediately).
   - Run `tide install <app_id>`.
   - Smoke-test one real turn with `tide chat <app_id> -p "hello"` (or `tide app-status <app_id>` when external credentials are pending) and give the developer `tide chat <app_id>`.
"###;

pub const EMBEDDED_SKILL_CODING_AGENT: &str = r###"# Coding & CLI/IDE Assistant Builder Skill (`/coding-agent`)

Build a high-performance repository coding, DevOps, or security assistant (on par with Tide Build or Claude Code) that works both in `tide chat <app_id>` and in any custom `/v1` IDE or terminal client.

## 1. Authoritative Reference Pages (Read via `tide docs`)

Consult these exact pages when tailoring modes, tool budgets, guards, or client tools:
- End-to-end coding agent guide: `tide docs howtos/build-a-coding-assistant`
- Modes & per-mode `tool_grants` filtering: `tide docs language/modes`
- Tool approval policies & risk guards: `tide docs language/guard`
- UI manifest & `client_tools` (`open_file`, `open_diff`, `open_preview`): `tide docs language/client-manifest`
- Core workspace modules: `tide docs reference/modules/filesystem`, `tide docs reference/modules/bash`, `tide docs reference/modules/vcs`, `tide docs reference/modules/lsp`

## 2. Production Coding Agent Architecture

A first-class TideRT coding agent combines 6 building blocks:
1. **Coding identity & workspace**:
   - `app.category: coding`
   - `runtime.workdir_mode: auto`
   - `ui.features: { attachments: true, slash_commands: true, skills: true, tasks_panel: true, tools_panel: true, show_work: true }`
   - `ui.workspace: { default_open: true, position: right, default_view: code, shown_views: [code, changes], diff_stats_bar: true }`
2. **Structured execution modes (`runtime.modes`)**:
   - `default_mode: build` and `agent_can_switch_mode: true`.
   - `plan` mode: read-only `tool_grants` (`filesystem: [read, glob, grep]`, `vcs: [git_status, git]`, `lsp: [diagnostics]`, `context_builder`), instructing the agent to clarify via `ask_user` and submit a blueprint via `ask_user(response_type: "plan")` before switching to `build`.
   - `build` mode: full read/write/shell/sub-agent grants, tracking tasks live via `memory.set_goal`, `memory.task_create`, and `memory.task_update`.
   - `review` mode: read-only source + `bash: [run]` for non-mutating tests/linters + `vcs` diff audit.
3. **Focused tool injection (`runtime.tool_injection: focused`)**:
   - Keep prompt token usage minimal while exposing 50+ tools by setting `tool_focus: { budget: 14000, add_used: immediately, core: [filesystem.read, filesystem.edit, filesystem.write, filesystem.glob, filesystem.grep, bash.run, vcs, lsp] }`.
4. **Specialist sub-agents (`runtime.sub_agents` + `agent_spawn`)**:
   - Keep the coordinator's context clean by delegating broad repo searches to an `explorer` specialist (`filesystem: [read, glob, grep]`, `vcs: [git_status, git]`) and test/build runs to a `verifier` specialist (`bash: [run]`, `filesystem: [read, glob, grep]`).
5. **Human-in-the-loop safety (`tools.capabilities.approve`)**:
   - Auto-grant safe tools (`default_policy: auto`) while requiring explicit user approval on destructive actions:
     - `{ module: filesystem, tools: [delete], reason: "Confirm file deletion" }`
     - `{ module: vcs, tools: [commit_push, open_pr], reason: "Confirm git push or PR creation" }`
6. **Gateway brain rule & verification**:
   - Run `tide models`, set `brain: { model: "<active-gateway-model>", max_tokens: 8192 }` on `main` and `4096` on specialists (no `provider` or `api_key`).
   - Run `tide lint <dir>`, `tide install <dir>`, and smoke-test `tide chat <app_id> -p "Summarize your modes and tools"`.
"###;

pub const EMBEDDED_SKILL_CONNECT_SAAS: &str = r###"# Connect TideRT Agent to a SaaS Product (`/connect-saas`)

Wire a TideRT agent end-to-end into the developer's existing web application, SaaS backend, or API codebase so every signed-in user talks to the agent with their own permissions and live approvals.

## 1. Authoritative Reference Pages (Read via `tide docs`)

Consult exact TideRT specifications whenever needed:
- Complete 4-part SaaS architecture: `tide docs howtos/connect-your-saas`
- Existing IdP JWT exchange (Supabase, Auth0, Clerk, custom OIDC): `tide docs howtos/use-your-existing-users`
- Server keys (`sk_`) vs browser/client tokens (`eut_`): `tide docs api/api-index#three-ways-to-authenticate` and `tide docs api/api-users#client-tokens-post-v1-users-id-token`
- Embedding the live `/v1` SSE chat & approval cards: `tide docs api/api-your-interface`

## 2. Mandatory 4-Part Implementation in the Developer's Repo

First inspect the repository (`filesystem.glob` and `filesystem.read`) to detect the language, framework, auth middleware, and existing routes. Ask via `ask_user` ONLY when genuine product ambiguity exists; when the brief already specifies the tools and approval rules, implement directly without unnecessary detours.

### Part 1: Authenticated Stateless MCP Endpoint (`POST /mcp`)
- Expose 2 to 10 domain tools named `verb_object` (`list_orders`, `refund_order`).
- Verify `Authorization: Bearer <user_token>` **first** at the top of `POST /mcp` before dispatching any method (`401` if missing or invalid).
- **Never accept `user_id` as a tool parameter**: always derive the user/tenant strictly from the verified Bearer token so prompt injection can never cross tenant boundaries.
- Annotate tool risk (`readOnlyHint: true`, `idempotentHint: true`, `destructiveHint: true`) and return concise domain errors with `"isError": true`.
- **CRITICAL when implementing `/mcp` directly in JSON-RPC 2.0 without an official MCP SDK**: TideRT's MCP client executes the standard MCP handshake before discovering tools. Your `POST /mcp` handler MUST implement all 4 methods:
  1. `initialize` -> HTTP `200` JSON:
     `{"jsonrpc":"2.0","id":<id>,"result":{"protocolVersion":"2025-03-26","capabilities":{"tools":{}},"serverInfo":{"name":"<product>-mcp","version":"1.0.0"}}}`
  2. `notifications/initialized` (or any JSON-RPC notification without `"id"`) -> HTTP `202` with empty body.
  3. `tools/list` -> HTTP `200` JSON:
     `{"jsonrpc":"2.0","id":<id>,"result":{"tools":[{"name":"list_orders","description":"...","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":true}}]}}`
  4. `tools/call` (`params.name`, `params.arguments`) -> HTTP `200` JSON:
     `{"jsonrpc":"2.0","id":<id>,"result":{"content":[{"type":"text","text":"..."}],"isError":false}}`

### Part 2: Verified SaaS `app.yaml` Manifest (`<app_id>/app.yaml`)
- Run `tide models` via `bash.run` and copy the exact active model string character-for-character.
- Follow this verified structure:

```yaml
schema_version: 1

app:
  app_id: my-saas-agent
  name: "My SaaS Agent"
  version: "0.1.0"
  category: support
  description: "Authenticated assistant connected to My SaaS."

ui:
  greeting: "How can I help with your account?"
  features:
    show_work: false

runtime:
  mode: conversation
  entry_agent: main
  workdir_mode: none

agents:
  - id: main
    role: assistant
    brain:
      model: "<exact model copied from tide models>"
      max_tokens: 4096
    modules:
      - mcp
    system_prompt: |
      You are the assistant for signed-in users of this product.
      Always use your MCP tools to read or mutate live user data.
      When the user asks for an action gated by runtime approval (such as a refund or deletion), call that MCP tool directly with the requested arguments - never ask for text confirmation before calling the tool, because TideRT automatically presents a native tool approval card.

tools:
  modules:
    mcp:
      config:
        servers:
          product:
            transport: streamable_http
            url: http://127.0.0.1:3000/mcp
            auth:
              type: host_token
            forward_context: true
  capabilities:
    default_policy: auto
    grant:
      - module: mcp
    approve:
      - module: mcp
        tools: [refund_order]
        reason: "Confirm order refund"
```

- Leave `approval_card` unset by default so TideRT holds `tools/call` until the user approves; ONLY set `approval_card: true` when every approved tool in your `/mcp` server explicitly checks `params._meta.phase == "approval_card"` and returns a dry-run preview without mutating state.
- Validate with `tide lint <app_id>` until it prints `OK:` with zero errors, then register with `tide install <app_id>`.

### Part 3: Backend Token Exchange (`tide key create` -> `POST /v1/users/{user_id}/token`)
- Mint a server-side `sk_...` project secret key scoped to `<app_id>`:
  `tide key create --agent <app_id> -q`
- Keep `sk_...` strictly on the backend (e.g. `TIDE_PROJECT_KEY` env var; browser requests with `sk_` + `Origin` receive `403 server_only`).
- Add a backend route for signed-in users (e.g. `POST /api/chat-token`) that verifies the user's SaaS session/token and calls `POST http://127.0.0.1:8000/v1/users/{user_id}/token` with `Authorization: Bearer <sk_...>` and JSON body:
  `{"agents":["<app_id>"],"ttl":3600,"claims":{"name":"..."},"mcp_tokens":{"<server_id>":{"access_token":"<user_saas_bearer_token>"}}}`
  (IMPORTANT: `mcp_tokens.<server_id>` MUST be an object `{"access_token": "..."}` where `<server_id>` matches the key under `tools.modules.mcp.config.servers` in `app.yaml` - passing a bare string returns `422 mcp_tokens.<server_id>: must be an object`!), returning the short-lived `eut_...` token to the client.

### Part 4: Frontend Chat & Approval Handling
- Connect the UI (when the repo has a frontend) to TideRT `/v1` with `Authorization: Bearer <eut_...>`, streaming `POST /v1/conversations` and `POST /v1/conversations/{id}/messages` (`Accept: text/event-stream`), rendering `text.delta`, `approval.requested` (`kind: "tool_call"` -> `POST /v1/conversations/{id}/approvals/{approval_id}` with `{"decision":"approve"}` or `{"decision":"deny"}`), and `turn.ended`.

### Part 5: Mandatory End-to-End Verification Before Finishing
1. Run `tide lint <app_id>` (`OK:`) and `tide install <app_id>`.
2. Mint `TIDE_PROJECT_KEY=$(tide key create --agent <app_id> -q)`.
3. Run the temporary backend server (redirecting its stdout/stderr to a log file so pipes do not block: `TIDE_PROJECT_KEY=... <start_server> >/tmp/saas_verify.log 2>&1 & SRV_PID=$!; trap 'kill $SRV_PID 2>/dev/null' EXIT; sleep 1; curl ...`) and verify in one single `bash.run` command:
   - `POST /mcp` (`401` without auth, then `initialize`, `tools/list`, and `tools/call` with Bearer auth),
   - `POST /api/chat-token` returning `eut_...`,
   - `POST http://127.0.0.1:8000/v1/conversations` (`{"agent":"<app_id>","message":"...","wait":30}`) with `Authorization: Bearer <eut_...>` proving per-user tenant isolation and `waiting_approval` on gated tools!
"###;

pub const EMBEDDED_SKILL_BUILD_CLIENT: &str = r###"# Custom `/v1` Client & Interface Builder Skill (`/build-client`)

Build a custom Terminal CLI/TUI (like `tide`), Web chat/studio, Desktop IDE, or backend integration on top of TideRT Client API `/v1` using only the public `/v1` contract - zero runtime internal code required.

## 1. Authoritative `/v1` Specifications (Read via `tide docs` & `tide llms`)

Load only the specific `/v1` pages needed (or delegate a multi-endpoint digest to `tidert-docs`):
- Live machine-readable contract from the running runtime:
  - `tide llms <agent_id>` (`GET /v1/agents/{agent}/llms.txt` compiled from that agent's `app.yaml`)
- Core `/v1` guides:
  - Auth, CORS, envelopes, idempotency: `tide docs api/api-index`
  - Minimal 5-event UI to full studio guide: `tide docs api/api-your-interface`
  - Opening, streaming, resuming & resolving approvals: `tide docs api/api-conversations`
  - Agent manifest, files, connectors, skills, workspace: `tide docs api/api-agents-and-files`
  - Users, `eut_` tokens, claims & plans: `tide docs api/api-users`
- Exact wire schemas (OpenAPI `/v1` reference):
  - All 24 SSE event payloads: `tide docs api/reference/events --outline`, then `tide docs api/reference/events#<event>`
  - Shared objects (`Agent`, `Conversation`, `Message`, `Approval`): `tide docs api/reference/objects --outline`, then `tide docs api/reference/objects#approval`
  - Error codes & retry semantics: `tide docs api/reference/errors`

## 2. Architecture Checklist for Any Production `/v1` Client

1. **Manifest-Driven Adaptive UI (`GET /v1/agents/{agent}`)**:
   - Read `interface.greeting`, `interface.quick_prompts`, `interface.slash_commands`, `interface.modes` (`default_mode`), `interface.models`, `interface.workdir_mode`, `interface.attachments`, `interface.client_tools`, and `interface.features` (`show_work`, `thinking`, `workspace`, `subagents`, `user_skills`, `voice`).
   - Send `mode` ONLY when `interface.modes` is non-empty and declares that mode (sending an undeclared mode returns `422`).
   - Send `workdir` ONLY for workspace-enabled / coding agents (`workdir_mode != "none"`).
2. **Single-Request Streaming & Reconnection (`Accept: text/event-stream`)**:
   - Start a conversation + first turn in one stream via `POST /v1/conversations` (`Accept: text/event-stream`), reading the `conversation` header event for `id`, then `turn.started`, `thinking.delta`, `tool.call`, `tool.progress`, `tool.result`, `plan.updated`, `text.delta`, `usage.updated`, `context`, and `turn.ended`.
   - Send follow-up turns via `POST /v1/conversations/{id}/messages` (`Accept: text/event-stream`), advertising supported `client_tools` names.
   - Track each frame's `id: <seq>` (`data.seq`) and reconnect seamlessly with `GET /v1/conversations/{id}/events?since=<seq>` (or `Last-Event-ID`).
3. **Approvals, Structured Questions, Plans & Client Tools (`approval.requested`)**:
   - Inspect `kind` / `response_type` on `approval.requested` (`tide docs api/reference/objects#approval`):
     - Tool confirmation (`tool_call`), structured question/form (`question` / `answer`), plan review (`plan`), secret prompt (`secret`), mode switch (`mode_switch`), or client-executed UI tool (`client_tool`).
   - Resolve via `POST /v1/conversations/{conversation}/approvals/{id}` (routing to `event.conversation` when raised by a child sub-agent!).
4. **Files, Connectors & Verification**:
   - Upload attachments via `POST /v1/files` (`multipart/form-data`) and pass returned hashes/descriptors on the message.
   - Test the built client end-to-end against a real installed agent on the local runtime before finishing.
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

    let required_skills: &[(&str, &str)] = &[
        ("architect.md", EMBEDDED_SKILL_ARCHITECT),
        ("review.md", EMBEDDED_SKILL_REVIEW),
        ("test.md", EMBEDDED_SKILL_TEST),
        ("build-agent.md", EMBEDDED_SKILL_BUILD_AGENT),
        ("coding-agent.md", EMBEDDED_SKILL_CODING_AGENT),
        ("connect-saas.md", EMBEDDED_SKILL_CONNECT_SAAS),
        ("build-client.md", EMBEDDED_SKILL_BUILD_CLIENT),
    ];

    let stamp_path = bundle_dir.join(".bundle-version");
    let needs_write = std::fs::read_to_string(&stamp_path)
        .ok()
        .map(|s| s.trim().to_string())
        .as_deref()
        != Some(EMBEDDED_TIDECODE_VERSION)
        || std::fs::read_to_string(bundle_dir.join("app.yaml"))
            .ok()
            .as_deref()
            != Some(EMBEDDED_APP_YAML)
        || required_skills.iter().any(|&(name, expected)| {
            std::fs::read_to_string(skills_dir.join(name))
                .ok()
                .as_deref()
                != Some(expected)
        });

    if needs_write {
        std::fs::write(bundle_dir.join("app.yaml"), EMBEDDED_APP_YAML)
            .map_err(|e| format!("Cannot write bundled app.yaml: {e}"))?;
        for &(file_name, content) in required_skills {
            std::fs::write(skills_dir.join(file_name), content)
                .map_err(|e| format!("Cannot write bundled {file_name}: {e}"))?;
        }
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
        for skill_file in [
            "build-agent.md",
            "coding-agent.md",
            "connect-saas.md",
            "build-client.md",
            "architect.md",
            "review.md",
            "test.md",
        ] {
            assert!(
                bundle.join("skills").join(skill_file).is_file(),
                "Missing materialized skill {skill_file}"
            );
        }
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

        for embedded in [
            EMBEDDED_APP_YAML,
            EMBEDDED_SKILL_ARCHITECT,
            EMBEDDED_SKILL_REVIEW,
            EMBEDDED_SKILL_TEST,
            EMBEDDED_SKILL_BUILD_AGENT,
            EMBEDDED_SKILL_CODING_AGENT,
            EMBEDDED_SKILL_CONNECT_SAAS,
            EMBEDDED_SKILL_BUILD_CLIENT,
        ] {
            let low = embedded.to_lowercase();
            assert!(
                !low.contains("nzela") && !low.contains("digitorn"),
                "Bundled agent/skill text contains prohibited vendor string"
            );
        }
    }
}
