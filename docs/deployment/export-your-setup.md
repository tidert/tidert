---
id: export-your-setup
title: Keep your gateway setup in git
description: tide export writes the gateway's providers, keys by name, tiers, models with their routes, plans and settings into files you commit; tide diff and tide apply bring another gateway, staging or production, to the same setup.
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
  and `.env.example` lists the name. A key with several fields, such as
  an OAuth key, gets one name per field. Two keys whose names would read
  the same, such as `eu-west` and `eu_west`, get a short distinct suffix.
- **A route's headers are secrets too.** A route header such as `X-Api-Key`
  is written as `${secret.<MODEL>_<KEY>_X_API_KEY}`, never its value.
- **You can rename a secret** in the files: the next `tide export` keeps
  your name.
- **Git ignores the files that hold values.** `tide export` adds `.env`,
  `.env.*`, `!.env.example` and `.tide/` to `.gitignore`, so
  `.env.staging` or `.env.production` cannot be committed by mistake, and
  `.env.example` can.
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
that are not active, are left out and listed, with the routes that use
such a key. A key taken out of the live pool keeps `live_pool: false`.

## When something is deleted in the gateway

Its file is kept and listed:

```text
  ! stack/plans/old.yaml is no longer in the gateway (kept; --prune deletes it)
```

`tide export --prune` deletes those files.

## Apply it to another gateway

The same folder sets up another gateway, a staging or a production one.
Name it in `tide.yaml`, give its own values in `env/<environment>.yaml`,
and its keys in the environment or in `.env.<environment>`, which git
ignores. A key for `staging` is never read from `.env` or `.env.local`:
those two serve only the `local` environment.

```yaml title="tide.yaml"
format: 1
project: my-project
environments:
  staging:
    gateway: https://gateway.staging.example.com
```

Only the `local` environment may use the gateway of `tide dev`. Another
environment with no gateway in `tide.yaml` stops with its name and the
environments `tide.yaml` declares, so a misspelt `--env stagign` never
reaches a gateway. A `--gateway` or `TIDE_GATEWAY_URL` that differs from
the gateway `tide.yaml` gives that environment stops too.

```text title=".env.staging"
OPENAI_PRODUCTION_KEY=sk-...
```

`tide diff` shows what would change, field by field, and changes nothing:

```bash
TIDE_GATEWAY_ADMIN_KEY=... tide diff --env staging
```

```text
Gateway https://gateway.staging.example.com (environment `staging`):
  + providers/openai
  + credentials/openai.production
  + models/gpt-5
  + models/gpt-5 route via openai.production
  ~ plans/pro
      quota_def.requests.per_day.limit: 25000 → 20000
5 changes to make; 17 objects up to date.
New keys need: OPENAI_PRODUCTION_KEY
```

`tide apply` makes them, in order: tiers, providers, keys, models and
their routes, plans, then the spend cap and settings. It asks first; `--yes`
applies without asking, as in a CI job.

```bash
TIDE_GATEWAY_ADMIN_KEY=... tide apply --env staging --yes
```

Run `tide diff` again: it answers `Nothing to change`.

- **It creates and updates, it never deletes.** An object only the gateway
  has is listed as `only in the gateway (kept)`.
- **Nothing changes until everything is there.** A missing value of
  `env/<environment>.yaml`, a missing key for a new credential or route
  header, a route through a key that neither the files nor the gateway
  have, an unknown field or an unknown setting stops it before the first
  change, with the file and the name.
- **A key is sent once,** when its credential is created. A credential that
  already exists keeps its key: rotate it in the dashboard. Route headers
  are compared by name: adding or removing one is applied with its values,
  a new value for a header that exists is set in the dashboard.
- **A change the gateway refuses stops it** with the gateway's reason, for
  example a provider whose address changes while it has active keys. What
  was applied before is recorded, so fixing the file and running
  `tide apply` again finishes the rest.
- **A busy or unreachable gateway is retried.** An answer `429`, `502`,
  `503` or `504`, or a dropped connection, is tried again up to six times,
  waiting as long as its `Retry-After` asks, up to a minute. A creation
  whose answer was lost is checked in the gateway before it is sent again,
  so nothing is created twice. A page that is not JSON, such as a login
  page put in front of the gateway, stops it.
- **A stopped apply is finished by the next one.** Before its first change,
  `tide apply` writes in the gateway which objects it is about to change.
  If it is killed, for example by a cancelled CI job, the next `tide apply`
  says so and the files win for those objects: no false conflict. An
  object somebody changed by hand after the kill is a conflict, never
  overwritten without `--force`.
- **One apply at a time.** `tide apply` holds the gateway while it works. A
  second one says who holds it and waits for it, two minutes at most by
  default (`--wait <seconds>`, `--wait 0` to stop at once). A hold ends one
  minute after its last sign of life, so an apply that was killed never
  blocks the next one for longer. Once it holds the gateway, `tide apply`
  plans again: if the gateway changed meanwhile, it shows the new plan and
  asks again (with `--yes`, it goes on unless there is a conflict). An
  apply that loses its hold, for example on a laptop that slept, stops
  before its next change, and the gateway refuses any change it still
  sends. Each change carries the hold in a `Stack-Lock` header and the
  gateway answers `Stack-Lock-Checked: 1`; a proxy in front of the gateway
  must pass both on, or `tide apply` stops rather than run unprotected.

## Changes made in the gateway

Someone may change a plan in the gateway's dashboard, or an agent may
change it through the admin API, after an apply. `tide apply` does not
replace such a change. After each apply the gateway keeps, for every
object, a fingerprint of the file that was applied and of what the gateway
then held. The next `tide diff` compares the files, that record and the
gateway, object by object:

| Changed in git | Changed in the gateway | `tide apply` |
|---|---|---|
| no | no | nothing |
| yes | no | applies it |
| no | yes | keeps the gateway's: `= plans/trial changed in the gateway since the last apply (kept)` |
| yes | yes | stops: `x plans/trial changed both in git and in the gateway` |

A field added in the gateway that the files do not have, such as a
description, counts as a change made in the gateway.

To keep the gateway's version, `tide export --env <environment>` writes it
into the files: commit it, and the next `tide apply` records it. To keep
git's, `tide apply --force` applies the files' values over the gateway's.
A field the files do not have, such as a description added in the
dashboard, is never emptied: it stays as the gateway has it. To remove
it, remove it in the dashboard, or write it in the file with the value
you want.

The first apply to a gateway has no record yet: the files win, and `tide
diff` says so. A fingerprint holds no key: keys are left out before it is
computed. The record is read and written by the admin routes
`GET /admin/stack/applied` and `PUT /admin/stack/applied`; the hold by
`POST /admin/stack/lock` and `DELETE /admin/stack/lock`.


## Options

`tide export`:

| Option | Default | What it does |
|---|---|---|
| `[dir]` | current folder | The project folder |
| `--gateway <url>` | the gateway of `tide dev` | Gateway to read. Also `TIDE_GATEWAY_URL`. Its admin key comes from `TIDE_GATEWAY_ADMIN_KEY`. |
| `--env <name>` | `local` | Environment whose own values go to `env/<name>.yaml` |
| `--prune` | off | Delete the files of objects no longer in the gateway |

`tide diff` and `tide apply`:

| Option | Default | What it does |
|---|---|---|
| `[dir]` | current folder | The project folder |
| `--env <name>` | `local` | Its values come from `env/<name>.yaml`, its secrets from the environment then `.env.<name>` (for `local`: `.env.local`, then `.env`), and its gateway from `tide.yaml` |
| `--gateway <url>` | from `tide.yaml`, else the gateway of `tide dev` | Gateway to compare or change. Its admin key comes from `TIDE_GATEWAY_ADMIN_KEY`. |
| `--yes` | off | `tide apply` only: apply without asking |
| `--force` | off | `tide apply` only: also apply the files' values over what was changed in the gateway since the last apply |

A gateway newer than `tide` may have settings this `tide` does not know:
they are named in a `warning:` line instead of being dropped silently.
