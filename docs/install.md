---
id: install
title: Install
sidebar_label: Install
sidebar_position: 0
---

# Install

Two commands put TideRT on your machine and start it: the runtime, the
model gateway and its dashboard. The dashboard then takes you to a first
call, and a first agent is one file.

## From a release

Linux and macOS (amd64 and arm64):

```bash
curl -fsSL https://get.tidert.dev | bash
```

Windows (x64; Windows on Arm runs it through its built-in emulation), in PowerShell:

```powershell
iex "& { $(irm https://get.tidert.dev/install.ps1) }"
```

The installer checks each archive against the release's checksums, installs
`tide`, `tided` and `tide-gateway` in `~/.local/bin` (`%LOCALAPPDATA%\tide\bin`
on Windows), adds that folder to your `PATH` and ends with the command to run
next:

```text
✓ TideRT v0.7.2 is ready
✓ /home/you/.local/bin added to your PATH in /home/you/.bashrc

  Start it:   /home/you/.local/bin/tide dev
              (or tide dev in a new terminal)
```

On Linux and macOS it writes one line to the startup file of your shell:
`~/.bashrc` for bash (`~/.bash_profile` on macOS), `~/.zshrc` for zsh,
`~/.config/fish/conf.d/tide.fish` for fish, `~/.profile` for any other. A new
terminal finds `tide`; the one you installed from cannot, as the installer runs
in a process of its own, so it gives the full command for it. On Windows it adds
the folder to your user `PATH` and to the terminal you are in, where `tide dev`
works at once. Running the installer again adds nothing twice.

| Variable | Effect |
| --- | --- |
| `TIDE_VERSION=v0.7.2` | installs that version instead of the latest |
| `TIDE_NO_MODIFY_PATH=1` | leaves your `PATH` and your shell files alone: the installer prints the line to add |
| `TIDE_SKIP_SERVICE=1` | does not register `tided` as a service |

They go before `bash`: `curl -fsSL https://get.tidert.dev | TIDE_NO_MODIFY_PATH=1 bash`.
On Windows, set them first: `$env:TIDE_NO_MODIFY_PATH = "1"`.

## Runtime, gateway and dashboard in one command

```bash
tide dev
```

```text
  ✓ runtime    http://127.0.0.1:8000
  ✓ gateway    http://127.0.0.1:8002
  ✓ dashboard  http://127.0.0.1:8002/dashboard/
  data in ~/.tide/dev · gateway database: SQLite
  ✓ local models the gateway may call: Ollama :11434, LM Studio :1234, llama.cpp :8080
  ! vLLM's usual port 8000 is also a TideRT port, so it stays closed: start vLLM on another port and add --local-model 127.0.0.1:PORT
  ✓ dashboard opened in your browser, signed in

Logs in ~/.tide/dev/logs · Ctrl+C stops everything
```

### Its setup

The first launch opens the [setup](./gateway/access.md#the-first-launch-setup)
in the dashboard. Every step can be skipped and done later from its page.

1. **Database.** SQLite in `~/.tide/dev`, with nothing to install, or your
   own Postgres.
2. **Your account.** A username (`admin` unless you change it) and a password
   of 12 characters or more, to sign in to the dashboard.
3. **A provider.** Pick one in the list and paste its key: the gateway checks
   it with the provider before keeping it. A model running on your machine
   with Ollama, LM Studio or llama.cpp needs no key.
4. **Its models.** The list comes from the provider itself. Tick the models
   your apps may call: each is added with its price when the public price
   lists have it. A model on your machine needs no price.
5. **Ready.** Create an API key there: the page gives the command of a first
   call, with the key in it, written `$TIDE_KEY` below. The key is shown
   once; it is listed on **API Keys**.

```bash
curl http://127.0.0.1:8002/v1/chat/completions \
  -H "Authorization: Bearer $TIDE_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model": "qwen2.5:7b", "messages": [{"role": "user", "content": "Hello"}]}'
```

The call shows up in **Traces** with its messages, its tokens and its cost.
Any OpenAI SDK works the same way: its base URL is the gateway's `/v1`.

### Your first agent

Save this as `my-app/app.yaml`, with a model you added during the setup:

```yaml
schema_version: 1

app:
  app_id: my-app
  name: My App
  version: "0.1.0"

agents:
  - id: main
    brain:
      model: qwen2.5:7b
    system_prompt: You are a helpful assistant. Be concise.
```

```bash
tide install ./my-app
tide chat my-app
```

The agent calls its model through the gateway, which holds the provider
keys: the app carries none, and each of its calls is in **Traces** too.
[Getting started](language/01-getting-started.md) goes on from there: tools,
sessions, approvals.

A model served by Ollama answers with a 4096-token window unless you give it
more, and cuts anything longer without an error: an agent with tools often
passes that. [Getting started](language/01-getting-started.md#before-you-start)
shows how to give it a larger window.

### What `tide dev` does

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
  (it works once, for 2 minutes). On a machine with no browser, such as a
  server over SSH or a container, it says so and keeps running: run
  `tide dev --print-link` from a second terminal to get a link.
- **Before it talks to either service, it checks that the service is its
  own:** the gateway must give the instance id it was started with, and the
  runtime must publish the key `tide dev` holds. Anything else on those ports
  stops it.
- **Run it again** while it runs: it opens the dashboard once more. Ctrl+C
  stops both. `tide status` and `tide chat` find its runtime without any
  setting.

## The runtime as a service

On a server, run the runtime on its own. The installer registers `tided` as a
service for your user when the machine has a service manager (on Windows,
from an administrator terminal); `TIDE_SKIP_SERVICE=1` skips it. It also
writes a starting config, `~/.tide/config.yaml` (`%APPDATA%\tide\config.yaml`
on Windows).

Start the service with `tided -config ~/.tide/config.yaml start`, or run the
runtime in a terminal with `cd ~/.tide && tided -config ~/.tide/config.yaml run`.
`tide status` checks that it answers on `http://127.0.0.1:8000`. The starting
config keeps its database in `tide.db`, relative to the directory `tided` runs
from (`~/.tide` for the service): run every `tided` command from there, or set
`database.dsn` to an absolute path. Its data stays apart from `tide dev`'s,
so both can run side by side.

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
