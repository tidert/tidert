---
id: access
title: "Access: API keys, runtime tokens and the admin key"
sidebar_label: Access
---

# Access

Three kinds of callers reach the gateway, each with its own credential.

| Caller | Credential | Who the calls belong to |
| --- | --- | --- |
| Your backend, a script, an SDK, a coding tool | A gateway API key, `sk-tide-…` | The key's owner. |
| The TideRT runtime | A short-lived token signed by the runtime | The user the runtime names in the token. |
| You, in the dashboard or the admin API | The admin key, `TIDE_GATEWAY_ADMIN_KEY` | `admin`. |

## API keys

API keys are on unless `TIDE_GATEWAY_API_KEYS_ENABLED=off`; up to v0.6.3
they were off until `TIDE_GATEWAY_API_KEYS_ENABLED=1`. When they are off, the
API Keys page says so.

![API keys: every key, its owner, prefix, scopes and status](/img/gateway/api-keys.webp)

**API Keys → New key** creates a key that belongs to you. The token is shown
once, on the next screen; the gateway keeps only its SHA-256 hash, and the
list shows its prefix.

![The New API key dialog](/img/gateway/dialog-apikey.webp)

A key carries **scopes**. A call outside them is refused with `403` and the
code `forbidden_scope`:

| Scope | Allows |
| --- | --- |
| `chat:write` | `POST /v1/chat/completions`, `/v1/completions`, `/v1/responses`, `/v1/messages` and `/v1/embeddings`; sending traces and feedback (`POST /v1/traces`, `POST /v1/feedback`) |
| `embeddings:write` | `POST /v1/embeddings` only |
| `count_tokens:write` | `POST /v1/count_tokens` and `POST /v1/messages/count_tokens` |
| `models:read` | `GET /v1/models` |
| `usage:read` | The key owner's own usage, quota, traces and feedback: `GET /v1/usage/me*`, `/v1/quota/me`, `/v1/generation`, `/v1/traces*`, `/v1/feedback*` |
| `audio:write` | Transcription, speech and translation |
| `images:write` | Image generation and edits |
| `videos:write` | Video generation |
| `realtime:write` | `GET /v1/realtime`, voice over WebSocket |
| `decisions:write` | `POST /v1/decisions` |
| `evals:run` | `/v1/evals/*`, for a replay runner (enterprise) |
| `keys:read`, `keys:manage` | List, create, revoke and rotate keys from a program |

`chat:write` and `models:read` are the defaults. A key expires after 365
days unless you choose otherwise: 0 means never, and 5 years is the most.

The same thing through the API, with the admin key or a signed-in user's token:

```bash
curl -X POST http://127.0.0.1:8002/v1/api-keys \
  -H "Authorization: Bearer $TIDE_GATEWAY_ADMIN_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name": "Support assistant (production)", "expires_days": 365}'
```

The answer holds `token` (shown this once), `id`, `prefix`, `scopes` and
`expires_at`.

The **All keys** tab lists everyone's keys with their 30-day usage; **Your
keys** lists only yours. Revoked keys stay listed when you tick **include
revoked**.

### Use a key

Send it as a bearer token. Any OpenAI client works:

```python
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8002/v1", api_key="sk-tide-…")
reply = client.chat.completions.create(
    model="default",
    messages=[{"role": "user", "content": "Hello"}],
    extra_headers={"X-Runtime-App-Id": "support-assistant"},
)
```

The calls count against the plan of the key's owner. Add the
[attribution headers](./monitor.md#attribute-every-call) so that they show under
the right app and session.

## Runtime tokens

The runtime does not use API keys. For each model call it signs a short-lived
token (a JWT) naming the user and the audience `runtime-gateway`; the gateway
checks it against the runtime's published keys. The quickstart sets both
sides:

```yaml
runtime:
  environment:
    TIDE_AUTH__GATEWAY_TOKENS__ENABLED: "true"
    TIDE_WORKERS__LLM__GATEWAY_URL: http://127.0.0.1:8002
gateway:
  environment:
    TIDE_GATEWAY_AUTH_ISSUERS: '[{"issuer":"http://127.0.0.1:8000","jwks_url":"http://127.0.0.1:8000/.well-known/jwks.json","audience":"runtime-gateway"}]'
```

`TIDE_GATEWAY_AUTH_ISSUERS` is a list: add an entry for each runtime, or for
your own identity provider, so that its users' tokens are accepted too.
Because the user comes from the token, every call an agent makes is counted
against the right person's plan, with no key per user.

Which person depends on how the user reached the runtime:

| The user reached the runtime with | The call counts against |
| --- | --- |
| Their own token (token exchange, `tide login`) | That user (`shop:alice`) |
| Your product's API key and `Runtime-User` | The key's owner, for all the users of that key |

Calls made for users of an API key also carry `TIDE_GATEWAY_SERVICE_SECRET`,
which the runtime and the gateway must both set to the same value; the
gateway refuses them with `403` (`embed_scope`) otherwise.

## The admin key

`TIDE_GATEWAY_ADMIN_KEY` signs you into the dashboard and authorizes the admin
API (`/admin/*`). Treat it like a root password: anyone who holds it can read
usage, change plans and add credentials. The quickstart generates a random one
in `deploy/quickstart/.env`.

The dashboard runs in the browser, so the gateway must allow its origin:
`TIDE_GATEWAY_CORS_ALLOW_ORIGINS` lists them, separated by commas.
A dashboard served by the gateway itself, at `/dashboard/`, is on the
gateway's own origin and needs no CORS entry.

## A one-time sign-in link, on this machine

A gateway that listens on this machine alone (`127.0.0.1`, `::1` or
`localhost`) can open its dashboard without anyone pasting the admin key into a
browser. A program that holds the key asks for a code:

```bash
curl -s -X POST http://127.0.0.1:8002/admin/local-sign-in/codes \
  -H "Authorization: Bearer $TIDE_GATEWAY_ADMIN_KEY"
```

```json
{"code": "…", "expires_at": "2026-12-25T18:02:00Z", "expires_in": 120}
```

and opens `http://127.0.0.1:8002/dashboard/#code=<code>`. The dashboard
removes the code from the address at once and trades it for a session.

- The code is 256 random bits. It works once and for 2 minutes.
- It sits after `#`, so the browser never sends it to a server or a
  `Referer`.
- The gateway trades it only for a request from this machine, with a local
  `Host`, from its own page (the exact `Origin`), not through a proxy
  (`Forwarded` or `X-Forwarded-*`). A website that points its own name at
  `127.0.0.1` therefore gets `403`.
- The session lasts 8 hours and has the admin's rights. It lives in the
  gateway's memory: a restart ends it, except the restart `tide dev` makes
  when the setup changes the database, across which it keeps the sessions'
  SHA-256 in a file only you can read, deleted as soon as it is read. At most
  16 codes can wait at once.

A gateway that listens on the network has neither route.

## A username and a password

The dashboard can have one account, created during the
[setup](#the-first-launch-setup). Once it exists, the sign-in screen asks for
its username and password first; the admin key and the identity provider stay
below.

- The password takes 12 to 256 characters. The gateway keeps only its
  argon2id hash (19 MiB, 2 passes, a random salt).
- After 5 failures in 15 minutes for one username, or from one address,
  sign-in answers `429` with `Retry-After: 900`. An unknown username takes as
  long to refuse as a wrong password.
- A session lasts 12 hours and has the admin's rights. The gateway keeps only
  its SHA-256; signing out ends it at once.
- A second account cannot be created: the first one wins, even when two
  requests race.

```bash
curl -s -X POST http://127.0.0.1:8002/auth/password/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"…"}'
```

```json
{"token": "tide-session-…", "expires_at": "2026-12-27T06:00:00Z", "expires_in": 43200}
```

## The first-launch setup

Until it is finished, every page of the dashboard opens `/setup` once you are
signed in. With `tide dev` that is the one-time link, so the first launch
lands on it. On a server, sign in with the admin key first: no visitor can
reach the setup before the administrator.

1. **Its database**, only under `tide dev`: SQLite in `~/.tide/dev`, or a
   Postgres address. The address is tested before it is saved, in
   `~/.tide/dev/secrets/gateway-database-url`, readable by you alone; the
   gateway then restarts on it, empty, and the dashboard stays signed in.
   Elsewhere the database is `TIDE_GATEWAY_DATABASE_URL`, set where the
   gateway starts, and the step is not shown.
2. **Your account**: a username and a password.
3. **A provider** from the catalogue, with its key. A server on this machine
   such as Ollama needs none.
4. **Its models**: the ones the provider lists, added with their price.

Every step can be skipped, and **Skip setup** skips all of them. Settings →
**Run setup again** opens it once more; what is set stays.

| Route | Who | What |
| --- | --- | --- |
| `GET /setup/status` | anyone | `{"finished", "password_sign_in"}`, nothing more |
| `GET /admin/setup` | admin | finished or skipped, whether an account exists, the database driver |
| `POST /admin/setup/account` | admin | `{"username", "password"}`; `409` once an account exists |
| `POST /admin/setup/database` | admin | `{"driver": "sqlite" \| "postgres", "url"}`, under `tide dev` and before the setup ends; `409` otherwise |
| `POST /admin/setup/finish` | admin | `{"skipped": false}` |
| `POST /admin/setup/reopen` | admin | opens the setup again |
| `POST /auth/password/login` | anyone | `{"username", "password"}` |
| `POST /auth/password/logout` | the session | ends it |
