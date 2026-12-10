---
id: approvals
title: Approvals and permissions
sidebar_position: 6
---

# Approvals and permissions

`tools.capabilities` decides, for every tool call the model makes, whether it
runs, waits for your user's approval, or is refused.

```yaml
tools:
  modules:
    filesystem: {}
    mcp:
      config:
        servers:
          shop: { transport: streamable_http, url: "https://shop.example.com/mcp" }
  capabilities:
    grant:
      - module: filesystem
        tools: [read, glob, grep]
      - module: mcp
    approve:
      - module: filesystem
        tools: [write, edit, delete]
        reason: Changing a file needs the user's agreement
      - module: mcp
        tools: [refund_order]
    deny:
      - module: filesystem
        tools: [delete]
```

**Without a `capabilities` block, every tool of the declared modules runs
without asking**, except the risky ones below, which the model is not even
offered. Add a block as soon as an agent can change anything that matters.

## How a call is decided

Each rule names a `module`, and optionally its `tools` (all of them when
omitted). For one call, the first match wins, in this order:

1. `deny`: the call is refused, and the model is told why.
2. `approve`: the call waits for your user's decision.
3. `grant`: the call runs.
4. Otherwise `default_policy`: `approve` (the default), `auto` (runs) or
   `block` (refused).

An MCP server's tools are matched with `module: mcp`.

## Risky tools

Every tool has a risk level. A tool above `max_risk_level` (`medium` by
default) is not offered to the model, and refused if called, unless a `grant`
or `approve` rule names it. These tools are `high`:

`bash.run`, `appdb.run_sql`, `browser.act`, `database.connect`,
`rag.delete_knowledge_base`, `rag.reindex`.

So an agent that runs commands needs, for example:

```yaml
capabilities:
  approve:
    - module: bash
      tools: [run]
```

or `max_risk_level: high` to allow every risky tool through the other rules.

## The approval, on your screen

A call that needs approval stops the turn and sends an `approval.requested`
event: what the agent wants to do, with its parameters. Your user approves or
rejects, with a reason the agent reads:

```bash
curl -X POST http://127.0.0.1:8000/v1/conversations/$ID/approvals/$APPROVAL \
  -H "Authorization: Bearer $KEY" -H "Runtime-User: alice" \
  -H "Content-Type: application/json" -d '{"decision":"approve"}'
```

The call then runs and the turn goes on. Unanswered, the approval expires after
`approval_timeout` seconds (30 to 3600, one hour by default). The events and
the card are in [Plug in your interface](../integrate/your-interface.md#an-approval-card).
Your own MCP server can write the card the user sees:
[Your tools over MCP](mcp.md).

## Ask your user

Grant `ask_user` and the agent can ask a question, with choices, and wait for
the answer:

```yaml
capabilities:
  grant:
    - module: context_builder
      tools: [ask_user]
```

Your screen receives it as an approval of `kind: "question"`.

## Hide a module or tools

`hidden_modules` and `hidden_actions` (same form as a rule) take tools out of
the model's sight entirely; a call to them is refused.

```yaml
capabilities:
  hidden_modules: [workspace]
  hidden_actions:
    - module: filesystem
      tools: [delete]
```

## Rate limits

Calls per minute, per conversation's app, by module, by tool, or for every tool
(`"*"`):

```yaml
capabilities:
  rate_limits:
    http: 60
    http.post: 10
```
