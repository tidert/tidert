---
id: install
title: Install
sidebar_label: Install
sidebar_position: 0
---

# Install

The runtime is one Go program and its workers. Install a release on Linux,
macOS or Windows, or run it from the repository with Go 1.27 or Docker.

## From a release

Linux and macOS (amd64 and arm64):

```bash
curl -fsSL https://get.tidert.dev | bash
```

Windows (x64; Windows on Arm runs it through its built-in emulation), in PowerShell:

```powershell
iex "& { $(irm https://get.tidert.dev/install.ps1) }"
```

Both check each archive against the release's checksums, install `tide`, `tided`
and `tide-gateway` (in `~/.local/bin`, or `%LOCALAPPDATA%\tide\bin` added to
your `PATH` on Windows), write a starting config (`~/.tide/config.yaml`,
or `%APPDATA%\tide\config.yaml` on Windows) and register `tided` as a service
(on Windows, from an administrator terminal). Set `TIDE_VERSION=v0.5.0` to pick
a version, `TIDE_SKIP_SERVICE=1` to skip the service.

Start the service with `tided -config ~/.tide/config.yaml start`, or run the
runtime in a terminal with `cd ~/.tide && tided -config ~/.tide/config.yaml run`.
`tide status` checks that it answers on `http://127.0.0.1:8000`. The starting
config keeps its database in `tide.db`, relative to the directory `tided` runs
from (`~/.tide` for the service): run every `tided` command from there, or set
`database.dsn` to an absolute path. Then follow [Getting started](language/01-getting-started.md).

## Runtime, gateway and dashboard in one command

Once installed:

```bash
tide dev
```

```
  ✓ runtime    http://127.0.0.1:8000
  ✓ gateway    http://127.0.0.1:8013   (8002 is taken by another program)
  ✓ dashboard  http://127.0.0.1:8013/dashboard/
  ✓ dashboard opened in your browser, signed in
```

- `tide dev` starts `tided` and `tide-gateway` on this machine alone
  (`127.0.0.1`). The runtime's `workers.llm.gateway_url` points at that
  gateway, and the gateway accepts the runtime's own signed tokens, so no
  key is copied from one to the other.
- **Its keys** (the gateway's admin and master keys, an instance id) are drawn
  at random on the first run and kept in `~/.tide/dev/secrets`, readable by
  you alone. They are never shown. `tide dev` refuses to start when these
  files or folders can be read by other users of the machine.
- **Its data** lives in `~/.tide/dev`, apart from a runtime installed as a
  service: both can run side by side. Logs go to `~/.tide/dev/logs`.
- **Traces** keep every call with its messages, tool inputs and outputs,
  for 7 days: the data stays on this machine.
- **Ports:** it takes 8000 and 8002 when they are free, and else a free port
  that it names. It never stops the program that holds a port.
- **A model on your machine:** the gateway may call the usual ports of
  Ollama (11434), LM Studio (1234) and llama.cpp (8080) on this machine, and
  nothing else on it. vLLM's usual port, 8000, is also TideRT's, so it stays
  closed: start vLLM on another port and add `--local-model 127.0.0.1:PORT`
  (repeat it for several). `--no-local-models` opens none. The gateway honours
  these ports only while it listens on `127.0.0.1`; a gateway open to the
  network never calls its own machine through them.
- **The browser** opens the dashboard with a
  [one-time sign-in link](./gateway/access.md#a-one-time-sign-in-link-on-this-machine).
  `--no-open` skips the browser; `--print-link` prints that link instead
  (it works once, for 2 minutes).
- **Before it talks to either service, it checks that the service is its
  own:** the gateway must give the instance id it was started with, and the
  runtime must publish the key `tide dev` holds. Anything else on those ports
  stops it.
- **The first launch** opens the [setup](./gateway/access.md#the-first-launch-setup):
  the gateway's database (SQLite by default, or your Postgres), your account,
  a first provider with its key, then its models. Every step can be skipped.
- **Run it again** while it runs: it opens the dashboard once more. Ctrl+C
  stops both. `tide status` and `tide chat` find its runtime without any
  setting.

## With Docker: runtime, gateway and dashboard

```bash
git clone https://github.com/tidert/tidert.git
cd tidert/deploy/quickstart
./up.sh
```

On this machine only:

| | |
| --- | --- |
| Runtime | `http://127.0.0.1:8000` |
| Model gateway | `http://127.0.0.1:8002` |
| Gateway dashboard | `http://127.0.0.1:8080`, signed in with `TIDE_GATEWAY_ADMIN_KEY` from `deploy/quickstart/.env` |

In the dashboard, add a provider and its key, then a model: the runtime's
agents reach it through the gateway. [Get started with the gateway](./gateway/get-started.md)
walks through it step by step. `docker compose down` stops everything;
the data stays in Docker volumes.

## From source

```bash
git clone https://github.com/tidert/tidert.git
cd tidert/runtime
make build
./bin/tided -config config.example.yaml run
```

`make build` puts the runtime, its workers and the `tide` CLI in `runtime/bin/`. The gateway builds on its own in `gateway/`, its dashboard in `dashboard/`.
Every value of the config can come from the environment (`${NAME}`), so the
same file serves your laptop and your servers.

## Plug in your product

- [Connect your product](https://github.com/tidert/tidert/tree/main/runtime/examples/connect-your-product):
  a small shop with its own users, its tools over MCP, an approval card and
  its own chat page, running in a few minutes.
- [Plug in your interface](/docs/api/api-your-interface): what your screens
  send and the events they show.
- [Developer API](/docs/api/api-index): an API key in one command, or your
  users' own tokens.

## Write an agent

An agent is an `app.yaml`: its model, its instructions, its tools and the
actions that need a person's approval. [Getting started](language/01-getting-started.md)
installs a first one and talks to it with `tide chat`;
[Build a coding assistant](howtos/build-a-coding-assistant.md) builds an
agent that works in your repository; the [Tutorial](/docs/tutorial/) goes
from there to a production-shape app.

## Related

- [YAML building blocks](/docs/concepts/yaml-surface)
- [Deployment](/docs/deployment/)
