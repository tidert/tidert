---
id: deployment-index
title: Deployment
---

# Deployment

How to ship TideRT apps you wrote in YAML: local installs,
cloud preview, and production hardening tips for the app file.

## Pages

| Page | What it covers |
|------|----------------|
| [Cloud preview](cloud-preview.md) | Preview surfaces behind a reverse proxy |
| [Production checklist](../language/36-production.md) | Harden `app.yaml` (capabilities, credentials, sandbox) |
| [Multi-tenant installs](../language/45-multi-tenant.md) | System-wide vs per-user apps |

## Local shape

1. Install TideRT ([Install](../install.md)).
2. `tide install my-app.yaml` (compiles server-side and
   reports diagnostics if the YAML is broken)
3. `tide chat my-app` (conversation apps) or wait for
   triggers (background apps).

## Production tips for app authors

- `tools.capabilities.default_policy: block` with explicit grants
- Declare `security.credentials_schema` for user-supplied keys
- Prefer deny lists for write / shell when the agent is read-only
- Keep secrets in `{{secret.X}}`, never inline in git
- See [YAML building blocks](../concepts/yaml-surface.md)

## Traces of agent turns

`tided` sends each agent turn as an OpenTelemetry trace when the
standard OTLP variables are set:

| Variable | Value |
|----------|-------|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | The collector's base URL, for example `https://logfire-eu.pydantic.dev` |
| `OTEL_EXPORTER_OTLP_HEADERS` | Headers the collector needs, for example `Authorization=<write token>` |
| `OTEL_SERVICE_NAME` | The service name in the traces (default `tide`) |

A trace is one span per turn (session, app, user, agent, status,
tokens, cost, context size and pressure, compactions, retries,
errors) with one child span per tool call (name, duration, error).
Tool arguments and results are never sent. The spans are built from
the session events off the turn's path and exported in batches; when
the collector is slow, spans are dropped, the turn never waits.
Without an endpoint nothing is subscribed.

### One trace id for the turn and its model calls

Every model call a turn makes through the gateway carries a W3C
`traceparent` header. Its trace id and parent span id are derived from
the session and the turn, the same ids the turn's span gets. The
gateway stores them with each call it records (`trace_id`,
`parent_span_id`), and `GET /admin/usage/requests?trace_id=<id>`
lists the calls of one turn with their tokens, cache, cost, provider
and errors. The header is computed in memory, so a call never waits
for it. A gateway that receives no `traceparent`, or an invalid one,
records the call as before, and the runtime works with any gateway.

A sub-agent's turn joins the trace of the turn that started it: its
span hangs under that turn, and its own model calls and sub-agents
carry the same trace id. One user message is one trace, with every
sub-agent, every tool and every model call in it, however many run
at once.

The gateway exports each model call as a span when the same OTLP
variables are set on it (`OTEL_SERVICE_NAME` defaults to `gateway`).
A call that came with a `traceparent` hangs under that turn; any other
call is a trace of its own. The span covers the call and carries the
provider, model, input and output tokens (`gen_ai.*`), cache reads and
writes, billed and upstream cost, latency, attempts, the app, session,
agent and run, and the error class when it failed. Prompts and answers
are never exported. Spans are built on the usage recorder's background
workers after the call was answered and sent in batches; a slow
collector drops spans and never delays a call. The gateway works the
same with no runtime and no collector.

Operational hosting details (process layout, reverse proxies)
belong with your platform team; these docs stay focused on the
app YAML you deploy.
