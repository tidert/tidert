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

Operational hosting details (process layout, reverse proxies)
belong with your platform team; these docs stay focused on the
app YAML you deploy.
