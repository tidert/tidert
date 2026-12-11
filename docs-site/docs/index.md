---
id: index
title: TideRT
slug: /
sidebar_label: Overview
---

# TideRT

**The agent backend for your product.** You describe your agent in one file,
your product talks to it over an HTTP API, and TideRT runs everything in
between: the conversations, the live answer, your tools, the approvals, the
models and what they cost.

TideRT is not a framework. A framework gives you an agent loop; you still build
the server around it. TideRT is that server, finished:

| You would build around a framework | TideRT gives you |
| --- | --- |
| An HTTP API and a live stream for your screens | `/v1/conversations` and a resumable event stream ([Plug in your interface](integrate/your-interface.md)) |
| Sign-in for your users, and agents that act with *their* rights | Your identity provider's tokens, exchanged for runtime tokens ([Users](integrate/users.md)) |
| Storage of every conversation, recovery after a crash | Durable sessions on SQLite or Postgres |
| Calls to your product's own actions | Your tools over MCP, called with the user's token ([Your tools over MCP](build/mcp.md)) |
| "Are you sure?" before a sensitive action | Approvals your screen shows and your user answers ([Approvals](build/approvals.md)) |
| Model keys, fallback when a provider fails, cost per customer | The model gateway ([Gateway](gateway/index.md)) |

## How it fits

```
 your frontend ──► your server ──► TideRT runtime ──► model gateway ──► OpenAI, Anthropic, Ollama…
                                        │
                                        └──► your product's tools (MCP), with the user's token
```

Your screens never hold a key: they talk to your server, your server talks to
the runtime. The runtime is one Go program and its workers, on one Linux VM,
with SQLite or Postgres. No Kubernetes is required.

## Built to run many conversations at once

- Each turn runs in a goroutine; one process accepts up to 4,096 concurrent
  turns by default (`runtime.max_concurrent_turns_global`), with limits per app
  and per user.
- No turn, message or tool call queries the database on the hot path: the CI
  fails a change that adds one.
- A conversation survives a restart: its journal is stored, and a screen that
  reconnects resumes from the last event it received.

## Start

1. [Install](get-started/install.md) the runtime, the gateway and the dashboard.
2. [Quickstart](get-started/quickstart.md): your first agent and conversation
   in five minutes.
3. [Connect your product](get-started/connect-your-product.md): a shop with its
   own users, its tools over MCP, an approval card and its own chat page, on
   your machine.
