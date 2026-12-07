---
id: advanced-22-mcp
title: "Advanced 22 - MCP tool integration (Sequential Thinking)"
sidebar_label: "Advanced 22: MCP server"
---

The `mcp` module connects an app to any Model Context Protocol
server: official Anthropic servers (Sequential Thinking, Memory,
Filesystem, Fetch), community catalog entries (GitHub, Notion,
Slack), or anything published to the public MCP registry. This
tutorial wires Anthropic's `sequential-thinking` server (no
auth, no secrets) and demonstrates the catalog shorthand.

## What gets wired up

| Layer | Component |
|---|---|
| Server install | `npx -y @modelcontextprotocol/server-sequential-thinking` (catalog entry resolves the shorthand) |
| Transport | `stdio` (subprocess + JSON-RPC over stdin/stdout) |
| Tool exposed to the LLM | `mcp_sequential_thinking__sequentialthinking` (`mcp_<server>__<tool>`) |

The catalog ships ~30 server entries covering the popular ones;
for anything not in the catalog, spell out `command`/`args`/
`env`/`url` directly.

## The YAML

```yaml title="app.yaml"
app:
  app_id: tuto-mcp
  name: Tuto - MCP Tool Integration
  version: "1.0"

runtime:
  mode: conversation
  workdir_mode: none
  max_turns: 12
  timeout: 180
  tool_injection: direct
  direct_modules: [mcp]

agents:
  - id: main
    role: assistant
    brain:
      provider: openai
      backend: openai_compat
      model: gpt-5-mini
      config:
        api_key: placeholder
        base_url: https://api.openai.com/v1
      temperature: 0.2
      max_tokens: 4096
    system_prompt: |
      You are a reasoning assistant. For any non-trivial
      question, use the MCP `sequentialthinking` tool to break
      the problem into ordered thoughts. Each call records ONE
      thought with its number, total thought count, and a
      next_thought_needed boolean. Keep calling until
      next_thought_needed is false, then write the final answer.

tools:
  modules:
    mcp:
      config:
        servers:
          # Shorthand reference to the catalog entry for
          # sequential_thinking (no auth, just
          # `npx -y @modelcontextprotocol/server-sequential-thinking`).
          # An empty {} is enough - the catalog entry supplies the
          # command/args, there's nothing else to configure for a
          # server that takes no credentials.
          sequential_thinking: {}
  capabilities:
    default_policy: auto
    max_risk_level: medium
    grant:
      # MCP tools are virtual at runtime; grant the module wholesale.
      - module: mcp
```

Three things to know:

- **The shorthand `sequential_thinking: {}`** resolves through
  the daemon catalog to the full subprocess config. Anything not
  in the catalog needs the full config spelled out instead:

  ```yaml
  my_server:
    transport: stdio
    command: npx
    args: ["-y", "@scope/my-mcp-server"]
    env:
      MY_API_KEY: "{{secret.MY_KEY}}"
  ```

- **Agents call virtual MCP tools** (`mcp_<server>__<tool>`). Grant
  `module: mcp` (optionally tighten with name patterns later, or
  via `tools.capabilities.grant`/`deny`/`approve` like any other
  module).

## Deploy and run

```bash
fluxrt install tuto-mcp.yaml
fluxrt chat tuto-mcp
```

Type this as your message:

```text
A train leaves Paris at 14:00 going 200 km/h toward Marseille. Another train leaves Marseille at 14:30 going 240 km/h toward Paris. The cities are 800 km apart. Use the sequentialthinking MCP tool to break this into 4-5 ordered thoughts. Then give the final answer: at what time do they meet, and how far from Paris?
```

## Sample flow

The agent emits one MCP tool call per thought. Each call
returns the recorded thought back to the agent so it can
build on the previous step.

**Thought 1**:

```json
params:
{
  "thought": "Define start times and initial head start. Train A leaves Paris at 14:00 at 200 km/h. Train B leaves Marseille at 14:30 at 240 km/h. ...",
  "thoughtNumber": 1,
  "totalThoughts": 4,
  "nextThoughtNeeded": true
}
```

**Thought 2**:

```json
{
  "thought": "When Train B departs (14:30), both trains move toward each other. Relative speed = 200 + 240 = 440 km/h. Time to close remaining 700 km = ...",
  "thoughtNumber": 2,
  "totalThoughts": 4,
  "nextThoughtNeeded": true
}
```

**Thought 3**:

```json
{
  "thought": "Convert 1.590909... h to minutes: 0.590909... * 60 = 35.454545... minutes ≈ 35 minutes 27.27 seconds. So meeting time after 14:30 is ...",
  "thoughtNumber": 3,
  "totalThoughts": 4,
  "nextThoughtNeeded": true
}
```

**Thought 4**:

```json
{
  "thought": "Distance traveled by Train A = speed * time since 14:00 = 200 km/h * 2.090909... h ...",
  "thoughtNumber": 4,
  "totalThoughts": 4,
  "nextThoughtNeeded": false
}
```

**Final answer**:

```text
Plan: I'll record 4 ordered thoughts with the
sequentialthinking MCP tool (already done). Now I present
the final answer based on those steps.

Final answer:
- They meet at approximately 16:05:27 (about 16:05 and 27 seconds).
- The meeting point is about 418.18 km from Paris (≈ 418.2 km).
```

Math check: at 14:30 Train A has covered 100 km, so 700 km
remain. Closing at 440 km/h: 700 / 440 = 1.59091 h = 95 min 27 s.
Meeting at 14:30 + 1:35:27 = 16:05:27. Distance from Paris:
100 + 200 × 1.59091 = 418.18 km.

## Other catalog entries you can swap in

Just replace `sequential_thinking` with one of these:

| Catalog id | Server | Auth field |
|---|---|---|
| `fetch` | Anthropic Fetch (HTTP GET) | none |
| `puppeteer` | Anthropic Puppeteer (browser automation) | none |
| `memory` | Anthropic Memory (KV store) | none |
| `filesystem` | Anthropic Filesystem (path-scoped) | `path:` (passed as a CLI arg) |
| `github` | GitHub repos / issues / PRs | `token:` → `GITHUB_PERSONAL_ACCESS_TOKEN` env |
| `notion` | Notion pages / databases | `token:` → `NOTION_API_KEY` env |
| `slack` | Slack messages / channels | `bot_token:` + `team_id:` → `SLACK_BOT_TOKEN` + `SLACK_TEAM_ID` env |
| `postgres` | PostgreSQL read-only queries | `connection_string:` (passed as a CLI arg, not an env var) |

For servers that need credentials, use the catalog entry's own
shorthand fields (each maps to the real env var, or a CLI arg
for entries like `postgres`/`filesystem` that take it that way):

```yaml
servers:
  github:
    token: "{{secret.GITHUB_TOKEN}}"
```

## When to reach for MCP

- A capability already lives in an MCP server (browser
  automation, Slack, GitHub, internal company tools) and you
  do not want to re-implement it as a FluxRT module.
- You want a well-defined tool surface with zero custom code:
  each app gets its own `mcp` module instance and its own
  subprocess per server it declares - two apps both connecting
  to `filesystem` run two independent subprocesses, no shared
  state between them.
- You need the LLM to call a tool that's already well-defined
  by an external spec (MCP enforces JSON-RPC schema, so the
  tool's params are typed and validated upstream).

For purely in-process actions (filesystem, shell, workspace,
RAG), a native FluxRT module is faster and avoids the
subprocess overhead. MCP is the bridge to "everything outside
the FluxRT codebase that speaks the protocol".
