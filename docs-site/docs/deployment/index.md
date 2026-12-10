---
id: deployment-index
title: Deployment
---

# Deployment

How to ship FluxRT apps you wrote in YAML: local installs,
cloud preview, and production hardening tips for the app file.

## Pages

| Page | What it covers |
|------|----------------|
| [Cloud preview](cloud-preview.md) | Preview surfaces behind a reverse proxy |
| [Production checklist](../language/36-production.md) | Harden `app.yaml` (capabilities, credentials, sandbox) |
| [Multi-tenant installs](../language/45-multi-tenant.md) | System-wide vs per-user apps |

## Local shape

1. Install FluxRT ([Install](../install.md)).
2. `fluxrt install my-app.yaml` (compiles server-side and
   reports diagnostics if the YAML is broken)
3. `fluxrt chat my-app` (conversation apps) or wait for
   triggers (background apps).

## Production tips for app authors

- `tools.capabilities.default_policy: block` with explicit grants
- Declare `security.credentials_schema` for user-supplied keys
- Prefer deny lists for write / shell when the agent is read-only
- Keep secrets in `{{secret.X}}`, never inline in git
- See [YAML building blocks](../concepts/yaml-surface.md)

## Traces of agent turns

`fluxrtd` sends each agent turn as an OpenTelemetry trace when the
standard OTLP variables are set:

| Variable | Value |
|----------|-------|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | The collector's base URL, for example `https://logfire-eu.pydantic.dev` |
| `OTEL_EXPORTER_OTLP_HEADERS` | Headers the collector needs, for example `Authorization=<write token>` |
| `OTEL_SERVICE_NAME` | The service name in the traces (default `fluxrt`) |

A trace is one span per turn (session, app, user, agent, status,
tokens, cost, context size and pressure, compactions, retries,
errors) with one child span per tool call (name, duration, error).
Tool arguments and results are never sent. The spans are built from
the session events off the turn's path and exported in batches; when
the collector is slow, spans are dropped, the turn never waits.
Without an endpoint nothing is subscribed.

Operational hosting details (process layout, reverse proxies)
belong with your platform team; these docs stay focused on the
app YAML you deploy.
