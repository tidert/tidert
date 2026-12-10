---
id: tools
title: Tools
sidebar_position: 4
---

# Tools

An agent acts through tools. They come from **modules**: the runtime's own
(files, HTTP, web search, a database, a browser…) and your product's, over
[MCP](mcp.md).

## Give an app its modules

Declare each module the app uses under `tools.modules`. **Only declared
modules exist for the app**: an agent never gets a module the app does not
declare.

```yaml
tools:
  modules:
    filesystem: {}
    web: {}
    http:
      config: {}
```

By default every agent of the app can call every declared module. To narrow
one agent, list what it may use; a module with a list of tools gives only
those:

```yaml
agents:
  - id: researcher
    role: worker
    modules:
      - web
      - filesystem: [read, glob, grep]

tools:
  modules:
    web: {}
    filesystem: {}
```

Who may call what, and what needs a person's approval, is set in
[Approvals and permissions](approvals.md).

## The runtime's modules

| Module | What it does | Tools |
| --- | --- | --- |
| `filesystem` | Read, write, edit, list and search files in the conversation's folder | `read`, `glob`, `grep`, `write`, `edit`, `multi_edit`, `delete` |
| `bash` | Run shell commands in the conversation's folder; see the sandbox in [Install](../get-started/install.md#what-the-runtime-needs) | `run` |
| `http` | Call external APIs, with an SSRF guard, auth, uploads and downloads | `request`, `get`, `post`, `put`, `patch`, `delete`, `head`, `download`, `upload` |
| `web` | Search the web and read pages as clean text | `search`, `fetch`, `search_images`, `read_business` |
| `browser` | Drive a real browser: open a page, act on it, read part of it | `open`, `act`, `read` |
| `database` | Connect to and query SQL or NoSQL databases behind a security policy | `connect`, `query`, `disconnect` |
| `appdb` | SQL on the app's own SQLite database, kept with the app | `run_sql` |
| `image` | Read, crop, resize, turn, retouch, split and combine the images of the folder | `info`, `edit`, `split`, `combine` |
| `rag` | Knowledge bases: ingest files, folders and websites, search them with citations | `query`, `ingest`, `ingest_file`, `ingest_directory`, `ingest_website`, `create_knowledge_base`, `list_knowledge_bases`… ([Knowledge base](knowledge.md)) |
| `scheduler` | Wake this conversation up later or on a schedule ("remind me every Monday") | `schedule`, `list`, `cancel` |
| `workspace` | Track the changes made in the conversation's folder, with Git: diff, commit, revert | `changes`, `diff`, `commit`, `revert`, `history`… |
| `mcp` | Your product's tools, and any MCP server | the server's tools ([Your tools over MCP](mcp.md)) |

Each conversation has its own folder: the files the agent writes, reads and
runs commands in.

## Settings of a module

```yaml
tools:
  modules:
    filesystem:
      constraints:
        allowed_actions: [read, glob, grep]
    bash:
      constraints:
        blocked_commands: [rm, curl]
    http:
      config: {}
      middleware:
        - name: retry
          config: { max_attempts: 3 }
```

| Key | What it does |
| --- | --- |
| `config` | The module's own settings. |
| `constraints.allowed_actions` | Only these tools of the module may run. |
| `constraints.blocked_actions` | These tools of the module never run. |
| `constraints.allowed_commands` | `bash`: only commands starting with these programs run. |
| `constraints.blocked_commands` | `bash`: commands starting with these programs never run. |
| `middleware` | Behaviour added to every call of the module (below). |

A call outside the constraints is refused before it reaches the module, and the
agent reads why.

### Tool middleware

| `name` | What it does | `config` |
| --- | --- | --- |
| `retry` | Retries a failed call | `max_attempts` (3), `base_delay`, `max_delay` (seconds), `backoff` (`exponential`) |
| `timeout` | Ends a call that takes too long | `seconds` (30) |
| `circuit_breaker` | Stops calling a module that keeps failing, then tries again | `failure_threshold` (3), `recovery_timeout` (60 s), `half_open_calls` (1) |
| `budget` | Caps the calls, or their cost, per hour | `max_calls_per_hour`, `cost_per_call`, `max_cost_per_hour` |
| `dedup` | Answers the same call made twice in a short time from the first result | `window_seconds` (5), `max_entries` |
| `semantic_cache` | Reuses the result of a very similar earlier call | `similarity_threshold` (0.85), `ttl` (300 s), `max_entries` |
| `audit` | Logs every call | `log_params`, `log_result` |
| `auto_heal` | Suggests other tools when a call fails | `max_suggestions` (3), `include_cross_server` |
| `cross_context` | Keeps a short summary of recent results to give the agent context | `max_entries`, `summary_max_chars`, `include_modules`, `exclude_modules` |

## The tools every agent has

Besides its modules, an agent gets the runtime's own tools, named
`context_builder.*` in events:

| Tool | What it does |
| --- | --- |
| `run_parallel` | Run several tool calls at once. |
| `background_run`, `wait` | Start a long call in the background, then wait for it. |
| `attach_file` | Attach a file of the conversation's folder to its answer. |
| `use_skill` | Read a skill, when the app has some: [Skills](skills.md). |
| `ask_user` | Ask your user a question, with choices, when the app grants it: [Approvals](approvals.md#ask-your-user). |
| `get_tool`, `execute_tool` | Read a tool's schema and call it, when tools are listed by name only (below). |

## Many tools: how the model sees them

When an agent has few tools, the model receives each one with its full
schema. When their descriptions would take too much of the model's context,
the runtime lists them by name and the agent finds the ones it needs with
`search_tools` and calls them with `execute_tool`. The choice is made per
agent; force it with `runtime.tool_injection: direct`, `compact_direct` or
`discovery`.
