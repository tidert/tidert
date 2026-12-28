---
id: export-your-setup
title: Keep your gateway setup in git
description: tide export writes the gateway's providers, keys by name, tiers, models with their routes, plans and settings into a project folder you can commit, review and share.
---

# Keep your gateway setup in git

`tide export` reads a running gateway and writes what was set up in it, in
the dashboard or by an agent, into plain files. Commit them: a change to a
plan or a route then shows in `git diff` and goes through review like code.

```bash
tide export
```

With no options it reads the gateway started by `tide dev` and writes into
the current folder. To read another gateway, give its address and its admin
key:

```bash
TIDE_GATEWAY_ADMIN_KEY=... tide export ./my-project --gateway https://gateway.example.com
```

```text
Exported 22 objects from http://127.0.0.1:8150 into ./my-project
  + .env.example
  + env/local.yaml
  + stack/credentials/openai.backup.yaml
  + stack/models/gpt-5.yaml
  + stack/plans/pro.yaml
  ...
4 secrets to provide for each environment, listed in .env.example (values are never exported).
3 values specific to `local` written to env/local.yaml.
```

Run it again: files that did not change are not rewritten, so the second
run reports `24 files unchanged`.

## What is written

| File | Holds |
|---|---|
| `stack/providers/<slug>.yaml` | A provider: name, address, protocol |
| `stack/credentials/<provider>.<label>.yaml` | A provider key **by name only**: its tier and the secret it needs |
| `stack/tiers/<slug>.yaml` | A tier and its failover behaviour |
| `stack/models/<alias>.yaml` | A model, its prices, and its routes by key name |
| `stack/plans/<id>.yaml` | A plan and its limits |
| `stack/gateway.yaml` | The spend cap and the gateway's editable settings |
| `env/<environment>.yaml` | Values that differ from one environment to another |
| `.env.example` | The names of the secrets each environment must provide |
| `tide.yaml` | The project, written once |

One file per object, keys sorted, without ids, dates or counters: two
people who change two different plans never get a git conflict. Field names
are those of the gateway's admin API.

```yaml title="stack/models/gpt-5.yaml"
alias: gpt-5
cost_per_1k_input_tokens: 0.00125
cost_per_1k_output_tokens: 0.01
kind: chat
provider_slug: openai
real_model_id: gpt-5
routes:
  - credential: openai.backup
    priority: 2
    real_model_id: gpt-5
```

## Secrets and local addresses

- **A key is never written.** Its file holds `${secret.OPENAI_BACKUP_KEY}`,
  and `.env.example` lists the name. `tide export` adds `.env`,
  `.env.local` and `.tide/` to `.gitignore`.
- **An address on your machine or your network** (`127.0.0.1`, `localhost`,
  a private IP, a Docker service name, `*.internal`, `*.local`, `*.lan`)
  becomes `${env.openai_base_url}`, and its value goes to
  `env/local.yaml`. Use `--env` to file it under another environment.
  Public addresses such as `https://api.openai.com/v1` stay as they are.
  Values you add to `env/<environment>.yaml` yourself are kept.

## What is not written

Users, the plans given to them, wallets, conversations, traces, usage, the
audit log, client API keys and the admin account: they are the data of
the environment, not its setup. Archived providers and models, and keys
that are not active, are left out and listed.

## When something is deleted in the gateway

Its file is kept and listed:

```text
  ! stack/plans/old.yaml is no longer in the gateway (kept; --prune deletes it)
```

`tide export --prune` deletes those files.

## Options

| Option | Default | What it does |
|---|---|---|
| `[dir]` | current folder | The project folder |
| `--gateway <url>` | the gateway of `tide dev` | Gateway to read. Also `TIDE_GATEWAY_URL`. Its admin key comes from `TIDE_GATEWAY_ADMIN_KEY`. |
| `--env <name>` | `local` | Environment whose own values go to `env/<name>.yaml` |
| `--prune` | off | Delete the files of objects no longer in the gateway |

A gateway newer than `tide` may have settings this `tide` does not know:
they are named in a `warning:` line instead of being dropped silently.
