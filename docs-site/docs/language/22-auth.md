---
id: auth
title: Authentication
sidebar_label: Authentication
---

The daemon's HTTP authentication surface (`/auth/*`) and the
JWT issuance / refresh / revocation flows are **not part of the
public documentation contract**.

Public clients should use the SDK or CLI to obtain and
refresh tokens automatically. Manual token handling is not
recommended.

| Need | Use |
|------|-----|
| Log in from the terminal | `fluxrt login` (CLI) |
| Check who you're signed in as | `fluxrt whoami` (CLI) |
| Pair a daemon with a hosted FluxRT account | Via cloud pairing config |

For direct HTTP integration outside of the SDKs, contact your
daemon administrator.

## Install visibility, not "scope"

There's no per-user "scope" that installs a private copy of an
app for each user. Who can see and run an app is a debug/production
visibility state, tied to who installed it - see
[Install visibility](45-multi-tenant.md).
