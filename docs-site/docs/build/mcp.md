---
id: mcp
title: Your tools over MCP
sidebar_position: 5
---

# Your tools over MCP

Your product gives the agent its own actions (read an order, refund it, move an
event) by serving them over the
[Model Context Protocol](https://modelcontextprotocol.io). The runtime connects
to your MCP server and the agent calls its tools like any other.

```yaml
tools:
  modules:
    mcp:
      config:
        servers:
          shop:
            transport: streamable_http
            url: https://shop.example.com/mcp
            timeout: 30
            auth:
              type: host_token
            forward_context: true
            approval_card: true
  capabilities:
    grant:
      - module: mcp
    approve:
      - module: mcp
        tools: [refund_order]
```

Each key under `servers` is a server's name. Its tools reach the agent as
`mcp_<server>.<tool>` (`mcp_shop.refund_order`); in permissions they are
matched with `module: mcp`.

A complete product doing all of this runs on your machine in
[Connect your product](../get-started/connect-your-product.md).

## A server's settings

| Key | What it does |
| --- | --- |
| `transport` | `streamable_http` (a server on the network), `sse` (older HTTP servers), or `stdio` (a program the runtime starts). |
| `url` | The server's address, for `streamable_http` and `sse`. |
| `headers` | Headers sent with every request, e.g. `Authorization: "Bearer {{env.SHOP_MCP_TOKEN}}"`. |
| `command`, `args`, `env` | The program to start, for `stdio`. It must be installed where the runtime runs. |
| `timeout` | Seconds a call may take. |
| `rate_limit_rpm` | Calls per minute to this server. |
| `auth.type: host_token` | Call the server with each user's own token, lent by your product (below). |
| `forward_context` | Send the conversation's `context` to the server, in `_meta.client_context`. |
| `approval_card` | Ask the server for the card the user approves (below). |

## Call your tools with the user's own rights

With `auth.type: host_token`, the runtime calls your server with the token of
the user the conversation belongs to. Your server checks it as it checks any
request from that user: the agent can do exactly what the user may do, and
nothing for anyone else.

Your server lends the token when it opens the user's session with the runtime,
after it has [exchanged the user's token](../integrate/users.md) for a runtime
token:

```bash
curl -X POST https://agents.example.com/api/apps/shop-assistant/mcp/shop/oauth-token \
  -H "Authorization: Bearer $RUNTIME_TOKEN" -H "Content-Type: application/json" \
  -d '{"access_token":"'"$USER_TOKEN"'","expires_in":3600}'
```

The token is kept for this app and this server only.

## The card your user approves

When a call needs approval (`capabilities.approve`) and the server has
`approval_card: true`, the runtime first calls the tool with
`_meta.phase = "approval_card"`. Your tool answers with the text of the card,
and **does nothing else**. The runtime shows that card to your user; once they
approve, it calls the tool again, normally, and the action runs once.

```go
if req.Params.Meta["phase"] == "approval_card" {
    return text("Refund order 1043\nCanvas tote · €18.90 → back to your card"), nil
}
// the real refund
```

Your user reads your words, not the tool's parameters.

## The page your user is on

With `forward_context: true`, what your server sends as `context` with a
message (the page, the selection) reaches your tools in
`_meta.client_context`, so a tool knows what "this event" means.

## Servers on your own network

With authentication on, the runtime refuses MCP servers on local or private
addresses, so an agent cannot be pointed at your internal services. Name the
private hosts you trust in `FLUXRT_MCP_PRIVATE_HOSTS`. `FLUXRT_EGRESS_GUARD=0`
turns the guard off; keep that for a laptop.

## Third-party servers

Any MCP server works the same way, for example one started by the runtime:

```yaml
tools:
  modules:
    mcp:
      config:
        servers:
          github:
            transport: stdio
            command: npx
            args: ["-y", "@modelcontextprotocol/server-github"]
            env:
              GITHUB_PERSONAL_ACCESS_TOKEN: "{{env.GITHUB_TOKEN}}"
```
