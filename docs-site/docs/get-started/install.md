---
id: install
title: Install
sidebar_position: 1
---

# Install

FluxRT has three parts. You need the runtime; the gateway and its dashboard
are optional.

| Part | What it does | Port |
| --- | --- | --- |
| Runtime (`fluxrtd` and its workers) | Runs your agents, their conversations and your tools; serves the API | 8000 |
| Model gateway (`fluxrt-gateway`) | Holds the model providers and their keys, routes and falls back between models, counts tokens and cost per user | 8002 |
| Dashboard | The gateway's admin screens: providers, models, users, usage | 8080 |

The `fluxrt` command line talks to the runtime: install an app, set its
secrets, chat with it.

## With Docker: the three parts in one command

You need Docker with Compose.

```bash
git clone https://github.com/fluxrt/fluxrt.git
cd fluxrt/deploy/quickstart
./up.sh
```

`up.sh` writes `deploy/quickstart/.env` once, with this installation's admin
and encryption keys, then starts the three containers. They listen on this
machine only:

| | |
| --- | --- |
| Runtime | `http://127.0.0.1:8000` |
| Gateway | `http://127.0.0.1:8002` |
| Dashboard | `http://127.0.0.1:8080`, signed in with `FLUXRT_GATEWAY_ADMIN_KEY` from `.env` |

In the dashboard, add a provider and its key, then a model: the runtime's
agents reach it through the gateway. `docker compose down` stops everything;
the data stays in Docker volumes. Keep `.env`: it holds the keys that encrypt
the gateway's provider keys.

## The binaries: Linux and macOS

```bash
curl -fsSL https://github.com/fluxrt/fluxrt/releases/latest/download/install.sh | bash
```

The script downloads the release for your system (amd64 or arm64), checks it
against the release's checksums, installs it in `~/.local/fluxrt`, links
`fluxrt`, `fluxrtd` and `fluxrt-gateway` in `~/.local/bin`, and writes
`~/.fluxrt/config.yaml` from the example configuration. It registers `fluxrtd`
as a service for your user when it can.

| Variable | Effect |
| --- | --- |
| `FLUXRT_VERSION=v0.1.0` | Install this release instead of the latest |
| `FLUXRT_DIR`, `FLUXRT_BIN_DIR` | Install and link elsewhere |
| `FLUXRT_SKIP_SERVICE=1` | Do not register the service |

Start the runtime, then check that the CLI reaches it:

```bash
fluxrtd -config ~/.fluxrt/config.yaml run
fluxrt status
```

On Windows, `install.ps1` from the same release does the same.

## From source

With Go 1.27 and `make`:

```bash
git clone https://github.com/fluxrt/fluxrt.git && cd fluxrt
make -C runtime build                                         # runtime and workers in runtime/bin/
(cd clients/cli && go build -o bin/fluxrt ./cmd/fluxrt)       # the fluxrt CLI
(cd gateway && go build -o bin/fluxrt-gateway ./cmd/gateway)  # the gateway
./runtime/bin/fluxrtd -config runtime/config.example.yaml run
```

## What the runtime needs

- Linux or macOS, amd64 or arm64. Run production on Linux: the command
  sandbox exists only there.
- SQLite (built in) or Postgres for its data.
- The `bash` tool runs commands in the conversation's folder. As soon as
  authentication is on, which the runtime requires before it listens on the
  network, commands run in a `bubblewrap` sandbox (no network, only the folder
  writable) and are refused when it cannot start: install `bubblewrap` on the
  server. On a runtime without authentication, which only listens on
  `127.0.0.1`, commands run as the runtime's own user. `FLUXRT_SANDBOX=bwrap`
  asks for the sandbox there too; `FLUXRT_SANDBOX=off` turns it off.

Next: [Quickstart](quickstart.md).
