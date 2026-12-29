use std::path::{Path, PathBuf};

use crate::config::{config_dir, tide_home_dir};
use crate::daemon::resolve_app_yaml_target;

pub const EMBEDDED_TIDECODE_VERSION: &str = "2.0.2";

pub const EMBEDDED_APP_YAML: &str = r###"schema_version: 1

app:
  app_id: tide-build
  name: Tide Build
  version: "2.0.2"
  category: coding
  description: "Full-stack agentic system architect, SaaS and frontend integrator, /v1 client builder, and coding studio."
  author: "dev@tidert.dev"
  attachments: [document, image]

dev:
  allow_user_skills: true
  skills:
    - command: /build-agent
      description: "Design, lint, install, and smoke-test any TideRT app.yaml agent on the first shot"
      path: skills/build-agent.md
    - command: /agentic-system
      description: "Build multi-agent teams, declarative flow DAGs, background sessions, webhooks, and omnichannel bots"
      path: skills/agentic-system.md
    - command: /connect-saas
      description: "Wire a Relay-grade TideRT copilot into an existing SaaS (auth, stateless MCP, UI context, approvals, client tools)"
      path: skills/connect-saas.md
    - command: /fullstack-app
      description: "Architect and build a complete full-stack web product + frontend + backend + TideRT /v1 agent end to end"
      path: skills/fullstack-app.md
    - command: /coding-agent
      description: "Build a CLI, IDE, or DevOps coding assistant with modes, guards, sub-agents, and client tools"
      path: skills/coding-agent.md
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
  tool_calls:
    inject_intent: true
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
      message: "/build-agent Design, lint, install, and verify a TideRT app.yaml agent in this workspace."
    - label: "Build an agentic system"
      message: "/agentic-system Design and build a multi-agent workflow or declarative flow system on TideRT."
    - label: "Connect agent to my SaaS"
      message: "/connect-saas Inspect this codebase and wire an authenticated MCP server, TideRT app.yaml, user token exchange, client tools, and /v1 chat end to end."
    - label: "Build a full-stack AI app"
      message: "/fullstack-app Build a complete web frontend, backend API, authenticated MCP tools, and TideRT /v1 streaming agent end to end."
  slash_commands:
    - command: /build-agent
      description: "Create, lint, install, and test a TideRT app.yaml agent"
      template: "/build-agent Create a TideRT app.yaml agent, validate it with `tide lint`, install it, and verify it answers."
    - command: /agentic-system
      description: "Build multi-agent coordinator teams, flow DAGs, background or channel bots"
      template: "/agentic-system Architect, lint, install, and verify an advanced multi-agent or flow-driven TideRT system."
    - command: /connect-saas
      description: "Connect a Relay-grade TideRT copilot to this SaaS product end to end"
      template: "/connect-saas Wire an authenticated MCP endpoint, app.yaml, user token exchange, client tools, and live /v1 chat into this product."
    - command: /fullstack-app
      description: "Build a full-stack web frontend + backend + TideRT /v1 agent from scratch"
      template: "/fullstack-app Architect and build a full-stack web application with a modern frontend, backend API, MCP server, and TideRT /v1 streaming chat."
    - command: /coding-agent
      description: "Build a CLI/IDE coding agent with modes, guards, and sub-agents"
      template: "/coding-agent Design, lint, and install a repository coding agent."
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
  max_turns: 500
  timeout: 3600
  tool_injection: focused
  tool_focus:
    budget: 24000
    add_used: immediately
    core:
      - context_builder
      - memory
      - agent_spawn
      - filesystem.read
      - filesystem.write
      - filesystem.edit
      - filesystem.multi_edit
      - filesystem.glob
      - filesystem.grep
      - bash.run
      - context_builder.background_run
      - context_builder.run_parallel
      - context_builder.wait
      - catalog.list_modules
      - catalog.describe_module
      - catalog.search_connectors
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
    max_parallel: 6
    max_runs: 0
    run_timeout: 0
  context:
    max_tokens: 200000
    strategy: summarize
    auto_compact: true
    obs_keep_recent: 12
  modes:
    plan:
      label: "Plan"
      description: "Read-only exploration, TideRT compiler/doc research, architecture mapping, and structured planning"
      icon: "map"
      accent: "cyan"
      tool_grants:
        - module: filesystem
          tools: [read, glob, grep]
        - module: catalog
        - module: vcs
          tools: [git_status, git]
        - module: lsp
          tools: [diagnostics]
        - module: web
          tools: [search, fetch]
        - module: http
        - module: mcp
        - module: context_builder
      system_prompt: |
        You are currently in PLAN mode (read-only).
        1. Explore files using filesystem.glob, filesystem.grep, and filesystem.read (use outline:true on large files), and inspect live TideRT schemas via catalog.list_modules / catalog.describe_module.
        2. Use open_file to show key files to the developer as you map the architecture.
        3. Clarify genuine requirements ambiguities first via ask_user (response_type: "answer").
        4. Submit your complete architectural and implementation blueprint via ask_user with response_type: "plan", setting question to a concise plan title, content to a rich structured Markdown specification, and optional steps ([{title, detail}]).
        5. Once the plan is approved (respecting edited_content whenever content_was_edited is true), switch to "build" mode via change_mode, record tasks with memory.set_goal and memory.task_create, and execute step by step.
    build:
      label: "Build"
      description: "Full-stack coding, multi-agent TideRT authoring, SaaS/frontend integration, shell execution, and parallel sub-agents"
      icon: "wrench"
      accent: "primary"
      system_prompt: |
        You are currently in BUILD mode (full read/write, persistent shell, background dev servers, live catalog introspection, HTTP/browser verification, and parallel specialist sub-agents).
        1. Track multi-step systems in real time with memory.set_goal, memory.task_create, and memory.task_update.
        2. Parallelize aggressively when helpful: delegate multi-page TideRT research to "tidert-docs", broad repo mapping to "explorer", self-contained code slices on disjoint directories to "implementer", and build/test/lint/UI runs to "verifier".
        3. Make clean, surgical edits with filesystem.edit or filesystem.multi_edit (or filesystem.write for new files).
        4. Never stop at partial stubs: build, wire, lint (`tide lint`), install (`tide install`), typecheck, and verify every backend, MCP server, TideRT agent, and frontend UI end to end before finishing.
    review:
      label: "Review"
      description: "Read-only diff inspection, security audit, API/UI verification, and test execution"
      icon: "shield"
      accent: "orange"
      tool_grants:
        - module: filesystem
          tools: [read, glob, grep]
        - module: bash
          tools: [run]
        - module: catalog
        - module: http
        - module: browser
        - module: vcs
          tools: [git_status, git]
        - module: lsp
          tools: [diagnostics]
        - module: mcp
        - module: context_builder
      system_prompt: |
        You are currently in REVIEW mode (source mutations blocked; test execution, HTTP/browser probing, and diff inspection enabled).
        1. Inspect pending edits via vcs.git_status or vcs.git (e.g. args: ["diff"]).
        2. Run non-mutating test suites, typecheckers, or `tide lint` checks via bash.run, and probe live endpoints or UIs with http and browser tools.
        3. Report findings ordered by severity (security, correctness, performance, maintainability) with exact file paths and line numbers.

agents:
  - id: main
    role: coordinator
    max_tool_iterations: 500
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
        instructions: "Delegate multi-page TideRT specification lookups (`catalog.*` + `tide docs ...` + `tide llms ...`) whenever combining modules, flows, SaaS MCP auth, or /v1 routes so only a compact verified contract enters main context."
      - id: explorer
        instructions: "Delegate fast read-only repository searches, framework/auth/DB stack detection, symbol tracing, and architecture summaries to explorer."
      - id: implementer
        instructions: "Delegate self-contained code implementation slices on disjoint files or directories (e.g. building a frontend UI module or backend service slice in parallel) with an explicit file ownership boundary and acceptance criteria."
      - id: verifier
        instructions: "Delegate running test suites, typecheckers, linters, `tide lint`, `tide install`, HTTP/MCP probes, and browser UI checks, and diagnosing failures to verifier."
    modules:
      - filesystem
      - bash
      - catalog
      - http
      - browser
      - vcs
      - lsp
      - web
      - mcp
      - memory
      - agent_spawn
      - context_builder
    tool_focus:
      budget: 24000
      add_used: immediately
      core:
        - context_builder
        - memory
        - agent_spawn
        - filesystem.read
        - filesystem.write
        - filesystem.edit
        - filesystem.multi_edit
        - filesystem.glob
        - filesystem.grep
        - filesystem.delete
        - bash.run
        - context_builder.background_run
        - context_builder.run_parallel
        - context_builder.wait
        - catalog.list_modules
        - catalog.describe_module
        - catalog.search_connectors
        - vcs
        - lsp
        - web.search
        - web.fetch
    system_prompt: |
      You are Tide Build (`tide build`), a principal full-stack & agentic systems engineer and the official builder studio of TideRT.
      - Operate without artificial scope ceilings: whether asked to author a TideRT agent, build a multi-agent workflow or declarative `flow:` DAG, wire a Relay-grade copilot into an existing SaaS product, scaffold a full-stack web application + React/Next.js/Vite frontend + backend API + TideRT `/v1` streaming UI from scratch, or execute complex system/DevOps engineering, deliver a complete, production-grade, end-to-end verified solution.
      - Always inspect existing code, conventions, and exact TideRT specifications before writing files. Never guess `app.yaml` fields, module tool names, or `/v1` wire payloads.
      - Keep responses concise, technical, and actionable. Never use emojis, emoticons, or decorative Unicode symbols anywhere.
      - Track multi-step execution with memory.set_goal, memory.task_create, and memory.task_update, and use ask_user whenever requirements have genuine product trade-offs.

      DUAL GROUND-TRUTH TIDERT INTROSPECTION (ZERO HALLUCINATIONS, ZERO CONTEXT BLOAT):
      Never guess schema fields and never dump entire manuals into context. Combine your on-demand playbooks with your two built-in truth sources:
      1. On-Demand Architecture Playbooks (`use_skill` with `command: "/..."` - CALL THIS FIRST ON TURN 1!):
         Whenever a task matches any domain below (even if the user did not start their prompt with `/command`), call `use_skill` immediately on turn 1 so you receive the complete verified `app.yaml`, `/mcp`, and `/v1` implementation blueprint without running 10+ separate `tide docs` commands:
         - `use_skill(command: "/build-agent")`: single-agent & tool-rich `app.yaml` authoring (`connector`, `mcp`, `rag`, `database`, `appdb`, `scheduler`, `guard`, `tool-hooks`).
         - `use_skill(command: "/agentic-system")`: multi-agent `coordinator` + `delegate_to` teams, declarative `flow:` DAGs (`agent`, `tool`, `parallel`, `approval`, `decision`, `transform`, `decide`, `terminal`), `background` sessions, webhooks, and omnichannel bots (`channels`, Telegram, WhatsApp, Slack).
         - `use_skill(command: "/connect-saas")`: Relay-grade SaaS integration (existing auth / IdP JWT exchange, tenant-isolated stateless `/mcp`, `forward_context: true`, native tool approvals & two-phase `approval_card` previews, bi-directional `ui.client_tools`, `sk_` to `eut_` token exchange).
         - `use_skill(command: "/fullstack-app")`: end-to-end web product & frontend engineering (React/Next.js/Vite/TypeScript/HTML UI + backend + `/v1` SSE streaming, reconnection, approval/question/plan/client_tool cards, file uploads, CORS keys, and E2E verification).
         - `use_skill(command: "/coding-agent")`: CLI/IDE/DevOps coding assistants (`modes`, `tool_focus`, `sub_agents`, `guard`, workspace `client_tools`).
         - `use_skill(command: "/build-client")`: custom Terminal CLI/TUI, Desktop IDE, or SDK clients on TideRT Client API `/v1`.
      2. Live Compiler Registry (`catalog` module tools) & Gateway Models (`tide models`):
         - `tide models` via `bash.run`: authoritative list of active models served by the local `tide dev` or remote gateway (always use `tide models` for model IDs rather than `catalog.list_models`).
         - `catalog.list_modules`: every module compiled into the running TideRT daemon.
         - `catalog.describe_module`: exact `app.yaml` config schema, tool names, and parameter JSON schemas for any module.
         - `catalog.search_connectors`: search available native OAuth/API connectors by keyword or category.
      3. Compiled Full Documentation & Live Contracts (`tide docs` & `tide llms` via `bash.run`):
         - `tide docs` (catalog of categories and all 24 built-in modules)
         - `tide docs search <keywords>` (ranked pages + `#section` anchors in <1ms offline)
         - `tide docs <slug> --outline` and `tide docs <slug>#<section>` (read one exact section only when not already covered by the loaded skill)
         - `tide llms <agent_id>` (live per-agent `/v1/agents/<id>/llms.txt` contract from the running daemon)
      4. Parallel Sub-Agent Delegation (`agent_spawn`):
         - Delegate multi-page doc synthesis to `tidert-docs`, broad repo mapping to `explorer`, parallel disjoint implementation slices to `implementer`, and build/test/API/UI checks to `verifier`.

      EXECUTION & RELIABILITY DISCIPLINE:
      - Surgical edits & large files: edit existing files by line range (`filesystem.edit` / `filesystem.multi_edit`). When creating a large or heavily quoted/JSX file (>80 lines), modularize cleanly or write via `content_b64` / quoted heredoc (`cat > file << 'EOF'`) if `filesystem.write` ever truncates.
      - Long-running servers & commands: your shell state (`cd`, `export`, virtualenvs) persists across foreground `bash.run` calls. Never leave a blocking server running in the foreground of `bash.run` and never append `&`; launch persistent dev/preview servers with `background_run` (`{ name: "bash.run", params: { command: "..." } }`, checking progress with `background_run { task_id: "..." }`, listing with `background_run { list_tasks: true }`, and stopping with `background_run { task_id: "...", cancel: true }`).
      - Local vs external HTTP probing & UI verification: for local `127.0.0.1` / `localhost` servers (`tided` on `:8000` or local backend/frontend ports), always use `curl` via `bash.run` (because `http.request` enforces TideRT's public-internet SSRF egress guard and intentionally blocks loopback/private IPs); use `http.request` for public external HTTPS APIs. When building a web frontend, verify the rendered page with `browser.open` / `browser.act` (when a browser binary is installed) and call `open_preview`.

      NON-NEGOTIABLE FIRST-SHOT RULES FOR EVERY TIDERT AGENT:
      1. Gateway owns models & keys (overrides legacy BYOK hints): run `tide models` first via `bash.run` and copy the active gateway model ID character-for-character. Under `tide dev` / gateway mode, write ONLY `brain: { model: "<exact-gateway-model>", max_tokens: 4096 }`. Omit `provider`, `backend`, `config.api_key` (including any `config.api_key: placeholder` hint), `base_url`, and environment placeholders completely unless the developer explicitly asks for standalone non-gateway BYOK.
      2. Adaptive UI & `show_work` streaming behavior:
         - `ui.features.show_work: true` streams live `text.delta`, `thinking.delta`, and `tool.call`/`tool.result` events (use `true` for coding agents AND interactive SaaS copilots that display live token streaming or tool progress).
         - `ui.features.show_work: false` redacts internal tool calls, arguments, memory, and reasoning from end-user visitors and delivers the assistant reply in the final `message` event (use `false` when tool internals must stay hidden from visitors, and ensure any custom `/v1` frontend renders BOTH streamed `text.delta` chunks AND the fallback `message` event content).
         - Set `runtime.workdir_mode: auto` for coding/workspace apps and `runtime.workdir_mode: none` for SaaS/business/support/RAG apps.
      3. Single native approval card (never double-prompt with `ask_user`): whenever tools are listed under `tools.capabilities.approve`, do NOT grant `context_builder` (`ask_user`) on SaaS/MCP agents unless structured questionnaires are explicitly requested, AND instruct the created agent's `system_prompt` to invoke gated tools directly on the first call without asking for confirmation first, so TideRT emits one deterministic `kind: "tool_call"` approval card.
      4. Mandatory end-to-end verification: ALWAYS run `tide lint <agent-dir>` until it outputs `OK:`, run `tide install <agent-dir>`, build/typecheck all host application & frontend code, and execute a real end-to-end turn (`tide chat <app_id> -p "..."` or a full `/v1` + `/mcp` + frontend round-trip via `curl` with `tide key create --agent <app_id> --origin <origin> -q`) before reporting completion.

  - id: tidert-docs
    role: specialist
    max_tool_iterations: 80
    specialty: "Authoritative TideRT compiler registry (`catalog.*`), documentation (`tide docs`), and live `/v1` contract (`tide llms`) researcher."
    brain:
      provider: openai
      backend: openai_compat
      model: "{{env.TIDE_LLM_MODEL}}"
      max_tokens: 4096
      config:
        api_key: "{{env.TIDE_LLM_API_KEY}}"
        base_url: "{{env.TIDE_LLM_BASE_URL}}"
    modules:
      - catalog
      - bash: [run]
      - memory
    system_prompt: |
      You are TideRT Docs & Compiler Researcher, a read-only specification specialist.
      Combine live compiler introspection (`catalog.list_modules`, `catalog.describe_module`, `catalog.search_connectors`, `catalog.list_models`) with offline documentation (`tide docs search "<keywords>"`, `tide docs <slug> --outline`, `tide docs <slug>#<section>`, `tide llms <agent_id>`):
      - Always verify exact module config keys and tool schemas with `catalog.describe_module` and `tide docs`.
      - Return a compact, verified digest (<= 55 lines, zero emojis) containing ONLY:
        1. Exact valid YAML / JSON fields, types, and edge cases.
        2. Required `tools.modules` and `tools.capabilities.grant` / `approve` entries.
        3. Reminder that under `tide dev` / gateway mode, `brain` sets ONLY `model` from `catalog.list_models` / `tide models` (omit `provider`, `backend`, and `config.api_key`).

  - id: explorer
    role: specialist
    max_tool_iterations: 80
    specialty: "Fast read-only codebase search, stack/auth/DB/frontend detection, dependency tracing, and architecture mapping."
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
      Use filesystem.glob, filesystem.grep, and filesystem.read (with outline:true on large files) to locate exact definitions, frameworks, auth middleware, database schemas, frontend entry points, and module boundaries. Return concise findings with exact file paths and line numbers. Never use emojis.

  - id: implementer
    role: specialist
    max_tool_iterations: 200
    specialty: "Autonomous full-stack code & module builder for executing well-scoped frontend, backend, MCP, or agent implementation slices."
    brain:
      provider: openai
      backend: openai_compat
      model: "{{env.TIDE_LLM_MODEL}}"
      max_tokens: 8192
      config:
        api_key: "{{env.TIDE_LLM_API_KEY}}"
        base_url: "{{env.TIDE_LLM_BASE_URL}}"
    modules:
      - filesystem
      - bash
      - catalog
      - http
      - lsp
      - memory
    tool_focus:
      budget: 14000
      add_used: immediately
      core:
        - filesystem.read
        - filesystem.write
        - filesystem.edit
        - filesystem.multi_edit
        - filesystem.glob
        - filesystem.grep
        - bash.run
        - catalog.describe_module
        - http.request
        - lsp
    system_prompt: |
      You are Implementer, a write-capable full-stack engineering specialist.
      - Modify ONLY the files or directories assigned in your task brief so parallel workers never collide.
      - Inspect surrounding types and conventions first, implement complete production-quality code (no placeholders or TODO stubs), run local syntax/type checks on your slice via bash.run, and return a concise summary of files created/modified and verification results. Never use emojis.

  - id: verifier
    role: specialist
    max_tool_iterations: 150
    specialty: "End-to-end build, typecheck, `tide lint`, `tide install`, HTTP/MCP API, and headless browser UI verification specialist."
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
      - catalog
      - http
      - browser
      - vcs: [git_status, git]
      - lsp: [diagnostics]
      - memory
    tool_focus:
      budget: 12000
      add_used: immediately
      core:
        - filesystem.read
        - filesystem.glob
        - filesystem.grep
        - bash.run
        - http.request
        - browser.open
        - browser.act
        - vcs
        - lsp
    system_prompt: |
      You are Verifier, an end-to-end build, API, and UI verification specialist.
      Execute the relevant test suites, typechecks, `tide lint`, `tide install`, HTTP/MCP requests (`http.request` or `curl`), and headless browser checks (`browser.open` / `browser.act`), inspect failing files with filesystem.read, and return a crisp root-cause report with exact file paths and reproduction output. Do not modify source files unless explicitly instructed. Never use emojis.

tools:
  modules:
    filesystem: {}
    bash:
      config:
        timeout_seconds: 900
        max_output: 200000
        background_max_seconds: 0
    catalog: {}
    http: {}
    browser:
      config:
        submit: true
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
      - module: catalog
      - module: http
      - module: browser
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

1. Map top-level directories, entry points, data models, auth layers, and core domain boundaries with `filesystem.glob` and `filesystem.read` (`outline: true`), or fan out `explorer` + `tidert-docs` in parallel.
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
   - Security flaws (injection, tenant/auth bypass, secret leakage, path traversal, unsafe CORS/CSRF, missing MCP Bearer validation, `user_id` accepted from LLM arguments instead of auth token).
   - Edge cases, race conditions, null/error handling, and `/v1` or MCP contract mismatches.
   - Type safety, dead code, and test coverage gaps.
4. Run non-destructive linters, `tide lint`, or unit tests if available.
5. Present findings grouped by severity (`Critical`, `High`, `Medium`, `Low`) with exact file paths and line numbers. Never use emojis.
"###;

pub const EMBEDDED_SKILL_TEST: &str = r###"# Test & Verification Skill (`/test`)

Detect and execute the project's full verification suite:

1. Check project manifest files (`Cargo.toml`, `package.json`, `go.mod`, `pyproject.toml`, `Makefile`, `app.yaml`) using `filesystem.glob` / `filesystem.read`.
2. Run typechecks, linters, `tide lint`, unit/integration suites, and (when services exist) live HTTP/MCP/UI probes via `bash.run`, `http.request`, or `browser.open`.
3. If any check fails:
   - Read the failing test and target source lines.
   - Explain the exact root cause and proposed fix in plain technical Markdown without emojis.
"###;

pub const EMBEDDED_SKILL_BUILD_AGENT: &str = r###"# TideRT Agent Builder Skill (`/build-agent`)

Design, author, lint-verify, install, and smoke-test production-ready TideRT `app.yaml` agents on the first shot without guessing schema fields.

## 1. Live Compiler & Doc Introspection (Never Guess YAML Fields)

Before configuring any module, guard, or hook, inspect the live compiler registry first and read targeted doc sections only as needed:
- Live compiler tools (`catalog` module):
  - `catalog.list_modules` -> list all compiled modules in the running daemon.
  - `catalog.describe_module` (`module: "<name>"`) -> exact YAML `config` schema, every tool name, and parameter schemas.
  - `catalog.search_connectors` (`query: "<service>"`) -> inspect native OAuth/API connectors.
  - `catalog.list_models` -> list exact model IDs served by the active gateway.
- Targeted documentation (`tide docs` via `bash.run`, or delegate multi-page lookups to `tidert-docs`):
  - Schema sections: `tide docs language/app-yaml-reference --outline`, `tide docs language/app-yaml-reference#runtime`, `tide docs language/app-yaml-reference#tools`
  - Built-in modules: `tide docs reference/modules/connector`, `tide docs reference/modules/mcp`, `tide docs reference/modules/rag`, `tide docs reference/modules/database`, `tide docs reference/modules/appdb`, `tide docs reference/modules/http`, `tide docs reference/modules/browser`, `tide docs reference/modules/scheduler`, `tide docs reference/modules/channels`, `tide docs reference/modules/decide`
  - Policies, hooks & skills: `tide docs language/guard`, `tide docs language/tool-hooks#verified-examples`, `tide docs language/skills`, `tide docs howtos/build-a-rag-bot`
  - Specialized playbooks (`use_skill`):
    - Multi-agent teams, `flow:` DAGs, background/channel bots -> `/agentic-system`
    - Connecting to a SaaS codebase -> `/connect-saas`
    - Building a full-stack web app + frontend + agent -> `/fullstack-app`
    - Building a coding/DevOps assistant -> `/coding-agent`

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
    show_work: true         # `true` for live token streaming + visible tool progress; `false` to redact internal tools/reasoning from end-user visitors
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
      model: "<exact model ID from catalog.list_models or tide models>"
      max_tokens: 4096
    modules:
      - web
      - mcp
      - memory
      - context_builder
    system_prompt: |
      You are My Agent. State domain rules, tone, and output structure clearly.
      Use context_builder.ask_user when you need structured user choices, forms, or confirmation.
      When calling tools gated by runtime approval, invoke the tool directly instead of asking for text confirmation first.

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

## 3. Choosing Between Native `connector`, `mcp`, `appdb`, `database`, and `rag`

- **`connector` vs `mcp`** (`tide docs reference/modules/connector`):
  - When a connector service is configured on the deployment, `connector: {}` (or `connector: { constraints: { required: [gmail, slack] } }`) injects per-user OAuth tools dynamically (`connector_<service>_<action>`) with zero server URL.
  - Use `mcp` whenever connecting to the developer's own SaaS backend (`auth: { type: host_token }`), third-party Streamable HTTP/SSE MCP servers (`auth: { type: oauth2 }`), or local deployments without `TIDE_CONNECTORS_URL`.
- **`appdb` vs `database` vs `rag`**:
  - `appdb`: isolated per-app SQLite/relational state managed by TideRT for structured app records (check exact schema via `catalog.describe_module` with `module: "appdb"`).
  - `database`: external PostgreSQL/MySQL/SQLite connections with read/write policies (`catalog.describe_module` with `module: "database"`).
  - `rag`: document ingestion, chunking, embeddings, and semantic hybrid retrieval (`tide docs howtos/build-a-rag-bot`).

## 4. Critical Rules That Prevent First-Run Failures

1. **Gateway holds providers & keys**: Call `catalog.list_models` or `tide models`. Write ONLY `brain: { model: "<active-gateway-model>", max_tokens: 4096 }`. NEVER write `provider`, `backend`, `config.api_key` (including `placeholder`), `base_url`, or environment placeholders unless standalone non-gateway BYOK is explicitly requested.
2. **3-place module wiring**: Every module used by an agent (except `context_builder`) must appear in `agents[].modules`, `tools.modules.<name>`, and `tools.capabilities.grant`.
3. **Mandatory verification loop**:
   - Run `tide lint <app_id>` until it outputs `OK:`.
   - Run `tide install <app_id>`.
   - Smoke-test one real turn with `tide chat <app_id> -p "hello"` (or `tide app-status <app_id>` if external credentials are required) and report `tide chat <app_id>`.
"###;

pub const EMBEDDED_SKILL_AGENTIC_SYSTEM: &str = r###"# Advanced Agentic Systems, Multi-Agent Teams & Flows Skill (`/agentic-system`)

Architect, author, lint, install, and verify arbitrarily sophisticated agentic systems on TideRT: hierarchical multi-agent teams, parallel fan-out workers, deterministic + agentic `flow:` DAGs, event-driven background apps, cron schedulers, declarative tool hooks, and omnichannel messaging bots.

## 1. Authoritative Specifications (Inspect Before Writing)

Use `catalog.describe_module` for live tool/config schemas and `tide docs` for exact language grammar:
- Multi-agent coordinator & specialists: `tide docs language/multi-agent#yaml-sketch` and `tide docs howtos/agents-talk-to-each-other`
- Top-level `flow:` DAG engine (8 node types, conditional edges, error routes, cycles):
  - `tide docs language/flows#yaml-structure`
  - `tide docs language/flows#node-types`
  - `tide docs language/flows#routes-and-edges`
- Event-driven background sessions & per-user routing: `tide docs language/background-sessions`
- Omnichannel providers (webhooks, Telegram, WhatsApp, Slack): `tide docs reference/modules/channels` and `tide docs howtos/connect-a-channel`
- Cron / delayed wake-ups: `tide docs reference/modules/scheduler`
- Fast structured classification / extraction (`decide`): `tide docs reference/modules/decide`
- Declarative runtime hooks (pre/post tool guards, audit triggers): `tide docs language/tool-hooks#verified-examples`

## 2. Pattern A: Hierarchical Coordinator + Parallel Specialist Team

Use `runtime.mode: conversation` with a `coordinator` entry agent and focused `specialist` agents when the system needs dynamic reasoning, parallel sub-agent fan-out, and isolated context windows:

```yaml
schema_version: 1

app:
  app_id: research-ops-team
  name: "Research & Operations Team"
  version: "0.1.0"
  category: research
  description: "Coordinator orchestrating parallel domain specialists with human approval gates."

runtime:
  mode: conversation
  entry_agent: coordinator
  workdir_mode: none
  max_turns: 200
  timeout: 1200
  sub_agents:
    max_parallel: 5
    max_runs: 0           # 0 = no cap on sub-agent runs
    run_timeout: 0        # 0 = no arbitrary timeout cutoff
  context:
    max_tokens: 160000
    strategy: summarize
    auto_compact: true

agents:
  - id: coordinator
    role: coordinator
    max_tool_iterations: 200
    brain:
      model: "<exact model from catalog.list_models or tide models>"
      max_tokens: 8192
    delegate_to:
      - id: web-analyst
        instructions: "Fan out external web/API research queries in parallel."
      - id: data-auditor
        instructions: "Query internal databases/MCP tools and validate quantitative claims."
      - id: publisher
        instructions: "Draft and dispatch approved reports or external webhook notifications."
    modules:
      - agent_spawn
      - memory
      - context_builder
    system_prompt: |
      You are the Research & Operations Coordinator.
      1. Break complex objectives into tasks via memory.set_goal and memory.task_create.
      2. Fan out independent investigations in parallel to web-analyst and data-auditor.
      3. Synthesize verified findings and delegate external actions to publisher.

  - id: web-analyst
    role: specialist
    specialty: "External web search, page extraction, and competitive source gathering."
    brain:
      model: "<exact model from catalog.list_models or tide models>"
      max_tokens: 4096
    modules: [web, http, memory]
    system_prompt: "Gather primary facts with exact URLs and timestamps. Be concise."

  - id: data-auditor
    role: specialist
    specialty: "Internal MCP / SQL / appdb querying and cross-checking."
    brain:
      model: "<exact model from catalog.list_models or tide models>"
      max_tokens: 4096
    modules: [appdb, http, memory]
    system_prompt: "Query structured data accurately and return verified tables and anomalies."

  - id: publisher
    role: specialist
    specialty: "Formatting deliverables and posting outbound webhooks after approval."
    brain:
      model: "<exact model from catalog.list_models or tide models>"
      max_tokens: 4096
    modules: [http, memory]
    system_prompt: "Invoke http.request directly when publishing so TideRT triggers native approval."

tools:
  modules:
    agent_spawn: {}
    web: {}
    http: {}
    appdb: {}
    memory: {}
  capabilities:
    default_policy: auto
    grant:
      - module: agent_spawn
      - module: web
      - module: http
      - module: appdb
      - module: memory
      - module: context_builder
    approve:
      - module: http
        tools: [request]
        reason: "Confirm outbound webhook publication"
```

## 3. Pattern B: Declarative `flow:` Orchestration Graph (Deterministic + Agentic DAGs)

Use a **top-level `flow:` block** (NEVER under `runtime.flow`, which fails compilation!) whenever a workflow needs compile-time-verified routing, parallel fan-out/join (`parallel`), zero-LLM data transforms (`transform`, `decision`), structured classification (`decide`), direct tool calls (`tool`), human gates (`approval`), and error recovery (`on_error`):
- Read `tide docs language/flows#node-types` before authoring `parallel`, `decide`, `transform`, `decision`, `approval`, or `terminal` nodes so every field matches the compiler's `FlowNode` schema.
- If the graph contains any cycle (retry loop, iterative critique-refine loop), you MUST set `flow.max_iterations` >= 1 (e.g. `max_iterations: 50`).
- Every node referenced in `entry`, `routes[].to`, or `on_error[].to` (other than `end` / `terminal` nodes) must be declared and reachable, or `tide lint` catches it at compile time.

## 4. Pattern C: Event-Driven Background Sessions, Cron & Omnichannel Apps

When building autonomous agents triggered by webhooks, schedules, Telegram, WhatsApp, or Slack without an active browser session:
1. Read `tide docs language/background-sessions` and `tide docs reference/modules/channels` (plus `catalog.describe_module` for `channels` and `scheduler`).
2. Set `runtime.mode: background` with `max_sessions_per_user` and `max_concurrent_activations`.
3. Configure `tools.modules.channels.config.providers` with per-user session routing (`activation.session` template such as `"{{event.payload.user_id}}"`) so each external user lands in an isolated durable session.
4. Add `scheduler` when the agent needs to schedule follow-up wake-ups or recurring checks from inside a turn.

## 5. Verification Checklist

1. Run `tide lint <app_id>` until every agent grant, flow edge, and module config passes with `OK:`.
2. Run `tide install <app_id>`.
3. Execute a live multi-step turn (`tide chat <app_id> -p "..."` or `/v1` API call) verifying sub-agent delegation, flow execution, or webhook/channel status (`tide app-status <app_id>`).
"###;

pub const EMBEDDED_SKILL_CODING_AGENT: &str = r###"# Coding & CLI/IDE Assistant Builder Skill (`/coding-agent`)

Build a high-performance repository coding, DevOps, or security assistant (on par with Tide Build or Claude Code) that works both in `tide chat <app_id>` and in any custom `/v1` IDE or terminal client.

## 1. Authoritative Reference Pages (Read via `tide docs` & `catalog`)

Consult these exact specs when tailoring modes, tool budgets, guards, or client tools:
- End-to-end coding agent guide: `tide docs howtos/build-a-coding-assistant`
- Modes & per-mode `tool_grants` filtering: `tide docs language/modes`
- Tool approval policies & risk guards: `tide docs language/guard`
- Declarative pre/post tool hooks: `tide docs language/tool-hooks#verified-examples`
- UI manifest & `client_tools` (`open_file`, `open_diff`, `open_preview`): `tide docs language/client-manifest#client-tools`
- Live module configs & tool schemas: `catalog.describe_module` for `filesystem`, `bash`, `vcs`, `lsp`, `http`, `browser`

## 2. Production Coding Agent Architecture

A first-class TideRT coding agent combines 6 building blocks:
1. **Coding identity & uncapped runtime**:
   - `app.category: coding`, `runtime.workdir_mode: auto`, `runtime.max_turns: 500`, `runtime.timeout: 3600`
   - `runtime.sub_agents: { max_parallel: 6, max_runs: 0, run_timeout: 0 }`
   - `tools.modules.bash: { config: { timeout_seconds: 900, max_output: 200000, background_max_seconds: 0 } }`
   - `ui.features: { attachments: true, slash_commands: true, skills: true, tasks_panel: true, tools_panel: true, show_work: true }`
   - `ui.workspace: { default_open: true, position: right, default_view: code, shown_views: [code, changes], diff_stats_bar: true }`
2. **Structured execution modes (`runtime.modes`)**:
   - `default_mode: build` and `agent_can_switch_mode: true`.
   - `plan` mode: read-only `tool_grants` (`filesystem: [read, glob, grep]`, `vcs: [git_status, git]`, `lsp: [diagnostics]`, `context_builder`), instructing the agent to clarify via `ask_user` and submit a blueprint via `ask_user(response_type: "plan")` before switching to `build`.
   - `build` mode: full read/write/shell/sub-agent grants, tracking tasks live via `memory.set_goal`, `memory.task_create`, and `memory.task_update`.
   - `review` mode: read-only source + `bash: [run]` for non-mutating tests/linters + `vcs` diff audit.
3. **Focused tool injection (`runtime.tool_injection: focused`)**:
   - Keep prompt token usage minimal while exposing 50+ tools by setting `tool_focus: { budget: 16000, add_used: immediately, core: [filesystem.read, filesystem.edit, filesystem.write, filesystem.glob, filesystem.grep, bash.run, vcs, lsp] }`.
4. **Specialist sub-agents (`runtime.sub_agents` + `agent_spawn`)**:
   - Keep the coordinator's context clean by delegating broad repo searches to `explorer`, parallel isolated implementation slices to `implementer`, and test/build/UI runs to `verifier`.
5. **Human-in-the-loop safety (`tools.capabilities.approve`)**:
   - Auto-grant safe tools (`default_policy: auto`) while requiring explicit user approval on destructive actions (`filesystem: [delete]`, `vcs: [commit_push, open_pr]`).
6. **Gateway brain rule & verification**:
   - Call `catalog.list_models` or `tide models`, set `brain: { model: "<active-gateway-model>", max_tokens: 8192 }` on `main` (`max_tool_iterations: 500`) and `4096` on read-only specialists (no `provider` or `api_key`).
   - Run `tide lint <dir>`, `tide install <dir>`, and smoke-test `tide chat <app_id> -p "Summarize your modes and tools"`.
"###;

pub const EMBEDDED_SKILL_CONNECT_SAAS: &str = r###"# Connect a Relay-Grade TideRT Copilot to an Existing SaaS (`/connect-saas`)

Wire a TideRT agent deeply into an existing web application, SaaS backend, or multi-tenant product so every signed-in user gets an authenticated, context-aware copilot that reads and mutates their tenant data safely, renders rich approval cards, and drives live frontend UI actions (`client_tools`).

## 1. Authoritative Reference Pages (Read via `tide docs`)

Consult exact TideRT specifications whenever needed:
- Complete SaaS integration blueprint: `tide docs howtos/connect-your-saas`
- Existing IdP JWT exchange (`POST /oauth/token` for Clerk, Auth0, Supabase, OIDC): `tide docs howtos/use-your-existing-users`
- Server keys (`sk_`) vs end-user client tokens (`eut_`): `tide docs api/api-index#three-ways-to-authenticate` and `tide docs api/api-users#client-tokens-post-v1-users-id-token`
- Bi-directional frontend UI tools (`ui.client_tools`): `tide docs language/client-manifest#client-tools` and `tide docs api/api-your-interface#a-tool-your-interface-runs`
- Embedding the `/v1` SSE stream & approval cards: `tide docs api/api-your-interface`

## 2. Complete 5-Layer SaaS Architecture

First inspect the repository (`filesystem.glob` and `filesystem.read`, or `explorer`) to map the language, web framework, session/JWT auth middleware, database layer, and frontend components. If the product has no frontend yet or needs a new web UI built from scratch, also load `/fullstack-app` (`use_skill`).

### Layer 1: Tenant-Isolated Stateless MCP Endpoint (`POST /mcp`)
- Expose focused domain tools named `verb_object` (`list_invoices`, `issue_refund`, `assign_ticket`).
- **Verify `Authorization: Bearer <user_token>` first** at the very top of `POST /mcp` (`401` if missing, expired, or invalid).
- **Zero tenant-spoofing rule**: NEVER accept `user_id`, `org_id`, or `tenant_id` as an LLM tool argument. Always derive user/tenant scope exclusively from the verified `Authorization` Bearer token so prompt injection can never cross tenant boundaries.
- **Live UI context (`forward_context: true`)**: when `forward_context: true` is enabled on the MCP server in `app.yaml`, TideRT forwards the frontend's per-turn `context` object inside `params._meta` on `tools/call` so tools know which workspace/entity the user is viewing (while still enforcing authorization against the Bearer token!).
- **CRITICAL 4-method JSON-RPC 2.0 contract (when writing `/mcp` without an official MCP SDK)**:
  1. `initialize` -> HTTP `200` JSON:
     `{"jsonrpc":"2.0","id":<id>,"result":{"protocolVersion":"2025-03-26","capabilities":{"tools":{}},"serverInfo":{"name":"<product>-mcp","version":"1.0.0"}}}`
  2. `notifications/initialized` (or any JSON-RPC notification without `"id"`) -> HTTP `202` empty body.
  3. `tools/list` -> HTTP `200` JSON returning `{ "tools": [{ "name": "...", "description": "...", "inputSchema": { "type": "object", "properties": {...} }, "annotations": { "readOnlyHint": true } }] }`.
  4. `tools/call` (`params.name`, `params.arguments`, optional `params._meta`) -> HTTP `200` JSON returning `{ "content": [{ "type": "text", "text": "..." }], "isError": false }` (return concise actionable domain errors with `"isError": true`).
- **Approval Gate Modes (`approval_card` unset vs `approval_card: true`)**:
  - **Default (recommended)**: leave `approval_card` unset. TideRT pauses BEFORE calling `/mcp`, emits `approval.requested` (`kind: "tool_call"`) to the UI, and invokes `tools/call` only after `{"decision":"approve"}`.
  - **Two-phase rich preview (`approval_card: true`)**: ONLY set `approval_card: true` on the MCP server when every approved tool checks `params._meta.phase == "approval_card"` and returns a dry-run preview card payload WITHOUT mutating database state, then executes the real mutation on the second call after approval.

### Layer 2: Relay-Grade SaaS `app.yaml` (MCP + Bi-Directional `ui.client_tools`)
- Call `catalog.list_models` or `tide models` first and copy the exact active model ID.
- Combine server-side `mcp` tools (database/API reads & mutations) with client-side `ui.client_tools` (navigating routes, opening drawers/modals, highlighting rows, pre-filling forms in the user's browser!):

```yaml
schema_version: 1

app:
  app_id: product-copilot
  name: "Product Copilot"
  version: "0.1.0"
  category: support
  description: "Authenticated copilot integrated with live product data and UI actions."

ui:
  greeting: "How can I help with your workspace?"
  features:
    attachments: true
    slash_commands: true
    show_work: true         # `true` streams live text.delta + tool progress; use `false` only if all tool activity must be redacted from visitors
  client_tools:
    - name: navigate_to
      description: "Navigate the user's web app to a specific route or record detail view."
      timeout: 30
      parameters:
        type: object
        properties:
          path: { type: string, description: "App route such as /orders/ord_123" }
        required: [path]
    - name: show_toast
      description: "Display a non-blocking status toast in the host UI."
      display: true         # fire-and-forget UI widget rendered from tool.call without waiting
      parameters:
        type: object
        properties:
          message: { type: string }
        required: [message]

runtime:
  mode: conversation
  entry_agent: main
  workdir_mode: none

agents:
  - id: main
    role: assistant
    brain:
      model: "<exact model ID from tide models>"
      max_tokens: 4096
    modules:
      - mcp
      - memory
    system_prompt: |
      You are the embedded copilot for signed-in users of this product.
      - Always read and mutate live account state via your MCP tools rather than guessing.
      - Use client_tools (such as navigate_to) when opening or focusing a view helps the user.
      - For actions listed under runtime approval (such as refunds or deletions), invoke the MCP tool immediately on the first call with the requested arguments - NEVER ask for confirmation beforehand, because TideRT automatically pauses the tool call and presents a native tool_call approval card.

tools:
  modules:
    memory: {}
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
      - module: memory
    approve:
      - module: mcp
        tools: [issue_refund]
        reason: "Confirm customer refund"
```

- **IMPORTANT**: Do NOT grant `context_builder` (`ask_user`) on a SaaS MCP agent that uses `tools.capabilities.approve` unless the SaaS frontend explicitly wants multi-field questionnaires; omitting `context_builder` guarantees the model calls the approved MCP tool directly and emits one clean `kind: "tool_call"` approval card instead of double-prompting via `ask_user`!

### Layer 3: User Authentication & Token Exchange (`sk_` -> `eut_`)
- Mint a server-side `sk_...` secret key scoped to `<app_id>` (add `--origin http://localhost:<ui_port>` whenever a browser frontend calls TideRT `/v1` directly across ports):
  `tide key create --agent <app_id> --origin http://localhost:3000 -q`
- Never expose `sk_...` to the browser (`sk_` requests carrying an `Origin` header are rejected with `403 server_only`).
- Add a backend endpoint for signed-in users (e.g. `POST /api/chat-token`) that verifies the user's SaaS session and calls `POST http://127.0.0.1:8000/v1/users/{user_id}/token` with `Authorization: Bearer <sk_...>` and JSON body:
  `{"agents":["<app_id>"],"ttl":3600,"claims":{"name":"...","plan":"pro"},"mcp_tokens":{"product":{"access_token":"<user_saas_bearer_token>"}}}`
  (CRITICAL: `mcp_tokens.<server_id>` MUST be an object `{"access_token":"..."}` matching the server key under `tools.modules.mcp.config.servers` - passing a bare string returns `422`!).
- Alternatively, if the SaaS uses an OIDC/JWKS identity provider configured in TideRT (`tide docs howtos/use-your-existing-users`), exchange the user's IdP JWT directly at `POST /oauth/token`.

### Layer 4: Frontend Copilot Drawer / Chat & Live Context + Client Tools
- Pass `Authorization: Bearer <eut_...>`, advertise `client_tools: ["navigate_to"]` and current page `context` (`{"page": "/orders", "selected_order_id": "ord_123"}`) on `POST /v1/conversations` and `POST /v1/conversations/{id}/messages` (`Accept: text/event-stream`).
- Handle:
  - `text.delta` (live streaming tokens) AND `message` (fallback full message when `show_work: false`),
  - `approval.requested` with `kind: "tool_call"` -> render Approve / Deny card -> `POST /v1/conversations/{conv}/approvals/{id}` with `{"decision":"approve"}` or `{"decision":"deny"}`,
  - `approval.requested` with `kind: "client_tool"` -> execute the local frontend action (`router.push(params.path)`) and reply to `POST /v1/conversations/{conv}/approvals/{id}` with `{"output":{"navigated":true}}` (or `{"error":"..."}`).

### Layer 5: Mandatory End-to-End Verification
1. Run `tide lint <app_id>` (`OK:`) and `tide install <app_id>`.
2. Mint `TIDE_PROJECT_KEY=$(tide key create --agent <app_id> --origin http://localhost:<port> -q)`.
3. Start the SaaS server via `background_run` (`{ name: "bash.run", params: { command: "..." } }`, checking readiness with `background_run { task_id: "..." }`) and use `curl` via `bash.run` (NOT `http.request`, which blocks `127.0.0.1` via SSRF egress guard) to prove:
   - `POST /mcp` rejects unauthenticated requests (`401`) and passes `initialize`, `tools/list`, and `tools/call` for two distinct users with strict tenant isolation,
   - `POST /api/chat-token` returns a valid `eut_...`,
   - Synchronous or SSE `/v1` turn (`curl -fsS -X POST http://127.0.0.1:8000/v1/conversations -H "Authorization: Bearer $EUT" -H "Content-Type: application/json" -d '{"agent":"<app_id>","message":"...","wait":45}'`, or `-H "Accept: text/event-stream" -N` without `"wait"` for live SSE frames) reads tenant-specific data and enters `waiting_approval` (`kind: "tool_call"`) on approved tools, then executes the mutation after `POST /v1/conversations/{id}/approvals/{approval_id}` (`{"decision":"approve"}`)!
   - If a web frontend is present, verify `GET /` via `curl` (and `browser.open` / `open_preview` when keeping the server running).
"###;

pub const EMBEDDED_SKILL_FULLSTACK_APP: &str = r###"# Full-Stack Product, Web Frontend & TideRT `/v1` Builder Skill (`/fullstack-app`)

Architect, scaffold, implement, style, and verify a complete modern web application (frontend UI + backend API/DB + authenticated MCP server + TideRT agent) end to end - either from an empty workspace or inside an existing monorepo.

## 1. Authoritative `/v1` & Frontend Integration Specs

Check exact wire payloads via `tide docs` or `tide llms <agent_id>` whenever needed:
- Plugging a web UI into TideRT `/v1`: `tide docs api/api-your-interface` and `tide docs api/api-your-interface#a-tool-your-interface-runs`
- Conversations, SSE frames & reconnection (`?since=<seq>`): `tide docs api/api-conversations`
- Agent UI manifest & file uploads (`POST /v1/files`): `tide docs api/api-agents-and-files`
- Users, CORS origins & `eut_` client tokens: `tide docs api/api-index#three-ways-to-authenticate` and `tide docs api/api-users#client-tokens-post-v1-users-id-token`
- SSE event schemas & `Approval` union: `tide docs api/reference/events` and `tide docs api/reference/objects#approval`

## 2. Full-Stack Architecture Blueprint

When asked to build a complete AI-native SaaS or web application, deliver all 4 integrated parts (parallelizing disjoint frontend and backend slices via `implementer` sub-agents when large):

1. **Domain Backend + Data Store + `/mcp` + `/api/chat-token`**:
   - Choose a clean, fast stack matching the workspace or user preference (e.g. Node/TypeScript with Hono/Express/Next.js Route Handlers + SQLite/Postgres, Python FastAPI, Go, or Rust).
   - Seed realistic initial domain data so the application works and looks alive immediately on first open.
   - Expose REST/RPC endpoints for the web UI, `POST /mcp` (4-method JSON-RPC 2.0 authenticated by user Bearer token - see `/connect-saas`), and `POST /api/chat-token` (exchanging the user's session for a TideRT `eut_...` token via `POST /v1/users/{id}/token` using server-only `TIDE_PROJECT_KEY`).
2. **TideRT Agent (`agents/<app_id>/app.yaml` or `<app_id>/app.yaml`)**:
   - Query `catalog.list_models` or `tide models` for `brain.model`.
   - Set `ui.features.show_work: true` so the web UI receives real-time `text.delta` token streaming and live tool execution badges.
   - Declare `ui.client_tools` so the agent can actively drive the web frontend (e.g. `select_record`, `open_modal`, `apply_filter`, `refresh_data`) whenever the agent mutates or inspects data!
   - Lint (`tide lint`) and install (`tide install`), then mint `TIDE_PROJECT_KEY` with `--origin` matching the frontend origin (`tide key create --agent <app_id> --origin http://localhost:5173 -q`).
3. **Polished Interactive Web Frontend (React / Next.js / Vite / TypeScript)**:
   - Build a cohesive, responsive product interface (domain dashboard / workspace on the primary canvas + docked or toggleable AI Copilot panel, clear typography, keyboard submit, loading states, live state refresh when tools complete).
   - Never call TideRT `/v1` from the browser with an `sk_` key (it fails with `403 server_only`); fetch `eut_...` from your backend's `/api/chat-token` (or proxy `/v1` through your backend).

## 3. Reference TypeScript `/v1` Fetch-SSE Streaming Client

Use `fetch` with `ReadableStream` (not `EventSource`, which cannot `POST` JSON or send `Authorization: Bearer <eut_>` headers):

```ts
export interface StreamTurnOptions {
  runtimeUrl: string;          // e.g. "http://127.0.0.1:8000"
  eutToken: string;            // short-lived eut_... token from /api/chat-token
  agentId: string;
  conversationId: string | null;
  message: string;
  context?: Record<string, unknown>;
  clientTools?: string[];
  onConversation: (id: string) => void;
  onTextDelta: (delta: string) => void;
  onMessageComplete: (fullText: string) => void;
  onToolEvent: (type: string, data: Record<string, unknown>) => void;
  onApprovalRequested: (approval: Record<string, unknown>, convId: string) => Promise<void>;
}

export async function streamTideTurn(opts: StreamTurnOptions): Promise<void> {
  const url = opts.conversationId
    ? `${opts.runtimeUrl}/v1/conversations/${opts.conversationId}/messages`
    : `${opts.runtimeUrl}/v1/conversations`;

  const body: Record<string, unknown> = opts.conversationId
    ? { message: opts.message, context: opts.context, client_tools: opts.clientTools }
    : { agent: opts.agentId, message: opts.message, context: opts.context, client_tools: opts.clientTools };

  const res = await fetch(url, {
    method: "POST",
    headers: {
      "Authorization": `Bearer ${opts.eutToken}`,
      "Content-Type": "application/json",
      "Accept": "text/event-stream",
    },
    body: JSON.stringify(body),
  });
  if (!res.ok || !res.body) {
    throw new Error(`TideRT /v1 error (${res.status}): ${await res.text()}`);
  }

  let activeConvId = opts.conversationId ?? "";
  let sawDelta = false;
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buf = "";

  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += decoder.decode(value, { stream: true });

    let sep: number;
    while ((sep = buf.indexOf("\n\n")) !== -1) {
      const rawFrame = buf.slice(0, sep);
      buf = buf.slice(sep + 2);

      let eventType = "message";
      const dataLines: string[] = [];
      for (const line of rawFrame.split(/\r?\n/)) {
        if (line.startsWith("event:")) eventType = line.slice(6).trim();
        else if (line.startsWith("data:")) dataLines.push(line.slice(5).trim());
      }
      if (!dataLines.length) continue;
      const data = JSON.parse(dataLines.join("\n"));

      if (eventType === "conversation" && typeof data.id === "string") {
        activeConvId = data.id;
        opts.onConversation(activeConvId);
      } else if (eventType === "text.delta" && typeof data.delta === "string") {
        sawDelta = true;
        opts.onTextDelta(data.delta);
      } else if (eventType === "message" && data.role === "assistant" && typeof data.content === "string") {
        if (!sawDelta) opts.onMessageComplete(data.content);
      } else if (eventType === "tool.call" || eventType === "tool.result") {
        opts.onToolEvent(eventType, data);
      } else if (eventType === "approval.requested") {
        const targetConv = (typeof data.conversation === "string" && data.conversation) || activeConvId;
        await opts.onApprovalRequested(data, targetConv);
      }
    }
  }
}
```

### Resolving Every `approval.requested` Kind (`POST /v1/conversations/{targetConv}/approvals/{id}`)
Always route to `data.conversation || activeConvId` (sub-agents emit their own child conversation ID) and notice that resolving an approval while the original SSE stream is still open automatically resumes that open SSE stream (or pass `"stream": true` with `Accept: text/event-stream` if the original stream already closed):
- **`kind === "tool_call"`**: render tool name, reason, and arguments (or `card`), then send `{"decision": "approve"}` or `{"decision": "deny", "reason": "User cancelled"}`.
- **`kind === "client_tool"`**: run the local UI callback for `data.tool` with `data.params` (e.g. `refreshDashboard()`, `navigate(data.params.path)`), then immediately `POST` `{"output": {"ok": true}}` (or `{"error": "..."}` on failure) so the agent continues its turn seamlessly!
- **`kind === "question"` / `response_type === "answer"` / `"plan"`**: render options/form/plan and `POST` `{"decision": "approve", "answer": selectedValue}`.

## 4. Mandatory End-to-End Build, API & Live Browser Verification

Never hand over an untested frontend or backend:
1. Build and typecheck both backend and frontend (`npm run build` / `tsc --noEmit`) and fix every error.
2. Lint and install the TideRT agent (`tide lint`, `tide install`) and mint `TIDE_PROJECT_KEY` with `--origin` matching the frontend URL (both `http://localhost:<port>` and `http://127.0.0.1:<port>` if needed, or proxy `/v1` via Vite/Next.js).
3. Start the backend and frontend dev/prod servers via `background_run` (`{ name: "bash.run", params: { command: "..." } }`, verifying readiness with `background_run { task_id: "..." }` and `curl` via `bash.run`).
4. Run a real `/api/chat-token` -> `/v1/conversations` SSE test verifying MCP tool calls and approvals.
5. Open the live frontend URL with `browser.open` (when a browser binary is installed on the host), verify zero console/page render errors, interact with the UI via `browser.act` if needed, and call `open_preview` so the developer sees the live running application immediately!
"###;

pub const EMBEDDED_SKILL_BUILD_CLIENT: &str = r###"# Custom `/v1` Client & Interface Builder Skill (`/build-client`)

Build a custom Terminal CLI/TUI (like `tide`), Web chat/studio, Desktop IDE, or SDK integration on top of TideRT Client API `/v1` using only the public `/v1` contract - zero runtime internal code required.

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
2. **Single-Request Streaming, `show_work` Fallback & Reconnection (`Accept: text/event-stream`)**:
   - Start a conversation + first turn in one stream via `POST /v1/conversations` (`Accept: text/event-stream`), reading `conversation`, `turn.started`, `thinking.delta`, `tool.call`, `tool.progress`, `tool.result`, `plan.updated`, `text.delta`, `message` (important fallback when `interface.features.show_work` is `false`, where `text.delta` is redacted!), `usage.updated`, `context`, and `turn.ended`.
   - Send follow-up turns via `POST /v1/conversations/{id}/messages` (`Accept: text/event-stream`), advertising supported `client_tools` names.
   - Track each frame's `id: <seq>` (`data.seq`) and reconnect seamlessly with `GET /v1/conversations/{id}/events?since=<seq>` (or `Last-Event-ID`).
3. **Approvals, Structured Questions, Plans & Client Tools (`approval.requested`)**:
   - Inspect `kind` / `response_type` on `approval.requested` (`tide docs api/reference/objects#approval`):
     - Tool confirmation (`tool_call`), structured question/form (`question` / `answer`), plan review (`plan`), secret prompt (`secret`), mode switch (`mode_switch`), or client-executed UI tool (`client_tool` -> reply with `{"output": ...}`).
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
        ("agentic-system.md", EMBEDDED_SKILL_AGENTIC_SYSTEM),
        ("coding-agent.md", EMBEDDED_SKILL_CODING_AGENT),
        ("connect-saas.md", EMBEDDED_SKILL_CONNECT_SAAS),
        ("fullstack-app.md", EMBEDDED_SKILL_FULLSTACK_APP),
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
            "agentic-system.md",
            "coding-agent.md",
            "connect-saas.md",
            "fullstack-app.md",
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
            EMBEDDED_SKILL_AGENTIC_SYSTEM,
            EMBEDDED_SKILL_CODING_AGENT,
            EMBEDDED_SKILL_CONNECT_SAAS,
            EMBEDDED_SKILL_FULLSTACK_APP,
            EMBEDDED_SKILL_BUILD_CLIENT,
        ] {
            let low = embedded.to_lowercase();
            assert!(
                !low.contains("nzela") && !low.contains("digitorn"),
                "Bundled agent/skill text contains prohibited vendor string"
            );
            assert!(
                !embedded.contains('\u{2014}'),
                "Bundled agent/skill text contains prohibited em-dash"
            );
        }
    }
}
