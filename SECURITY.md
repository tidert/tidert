# Security policy

## Reporting a vulnerability

Report it privately through GitHub: **Security → Report a vulnerability** on
this repository, or by mail to security@tidert.dev. Do not open a public issue.

Include the version or commit, the configuration that matters (without
secrets) and the steps to reproduce. You get an answer within 5 working days.

## Supported versions

Fixes land on `main` and in the next release. Run the latest release.

## Running a daemon safely

- A daemon without authentication (or in `auth.dev_mode`) belongs to whoever
  reaches it: it refuses to start on anything but a loopback address.
- On a server with authentication, agent commands run in a `bwrap` sandbox.
  Without `bwrap` they are refused.
- Only administrators install apps from a path of the server or have the
  daemon download an app's tools.
- Users of a trusted host application (`auth.issuers`) are namespaced, and the
  claims of their tokens give them no right on the daemon unless
  `trust_claims` is set. Their tokens are never forwarded.
- Keep secrets out of config files: every setting can come from a `TIDE_`
  environment variable.

## Threat model: MCP servers and connectors

Treat every configured **MCP server** and external **connector** as a separate
trust boundary. The points below distinguish between what the daemon **enforces
in code** and what remains an **operator recommendation**.

### Enforced guarantees

- **Remote vs `stdio` (`command`) installation:** Authenticated users may
  install and manage their own **remote** MCP servers. Only `stdio` servers
  (any spec with a non-empty `command`) require host administrator access, and
  are refused outright when host command execution is disabled on the daemon
  ([`api_mcp.go`](runtime/internal/transport/server/api_mcp.go),
  [`api_mcp_probe_test.go`](runtime/internal/transport/server/api_mcp_probe_test.go)).
- **Per-user isolation:** Managed MCP server records (`Install`, `List`, `Get`,
  `Update`, `Delete`, `Reveal`) and managed OAuth headers are scoped to
  `userIDOf(r.Context())`, isolating one user's connectors and secrets from
  another's ([`api_mcp.go`](runtime/internal/transport/server/api_mcp.go)).
- **`host_token` authentication:** Host-application tokens are **not**
  forwarded automatically and are **not** configured via `TIDE_` environment
  variables; with `host_token` auth, the host application explicitly lends the
  user's token to a server through the daemon API
  ([`host_token_test.go`](runtime/internal/transport/server/mcpoauth/host_token_test.go)).
- **OAuth sign-in callback binding:** Each MCP OAuth authorization flow binds
  its `state` with an HMAC-tagged cookie (`tide_mcp_oauth_<hash>` keyed by a
  SHA-256 hash of `state`, verified via `oauthStateTag`), and `state` is
  single-use (consumed by `TakeState`). A callback carrying another session's
  cookie is rejected with `400`; a callback with **no cookie** is redirected
  back to the app's `returnTo` URL (with `connect_state` and `connect_code`)
  so the app that started the sign-in completes it, or rejected with `400` if
  `returnTo` is empty or `state` is invalid/expired
  ([`api_mcp_oauth.go`](runtime/internal/transport/server/api_mcp_oauth.go)).
- **Sandboxed agent execution (`bwrap`) vs `stdio` MCP servers:** On servers
  with authentication, agent commands run inside a `bwrap` sandbox (and are
  refused if `bwrap` is unavailable); sandbox escape tests live in
  [`sandbox_escape_test.go`](runtime/internal/infrastructure/modules/bash/sandbox_escape_test.go).
  By contrast, **`stdio` MCP servers are not sandboxed**: they are spawned
  directly on the host with a filtered environment (`buildSafeEnv`) in
  [`client.go`](runtime/internal/infrastructure/modules/mcp/client.go), which
  is why installing them requires an administrator. Remote MCP servers run
  outside the daemon on their own host; their responses cross back into the
  daemon as untrusted data. MCP policy gates and rate limits are covered in
  [`mcp_security_test.go`](runtime/internal/application/policy/mcp_security_test.go).

### Operator recommendations

- Review third-party MCP servers and connectors before enabling them, and pin
  or audit remote endpoints you do not operate.
- Grant the narrowest credentials and scopes each connector needs.
- Keep static daemon secrets out of checked-in config files (use `TIDE_`
  environment variables for daemon settings).
