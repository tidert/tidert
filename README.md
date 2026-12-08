# FluxRT

**The complete agent backend, ready to plug into your product.**

Everything a team builds today around a framework like LangGraph, delivered as one Go runtime on a plain Linux VM: agents, API and live event stream, durable sessions, end users, MCP tools, human approvals, knowledge base and channels. No Kubernetes, no KVM, no license key in production. Your models, your infra.

Your product exposes its tools over MCP and its users through token exchange; its screens talk to the conversations API. Nothing to build around the engine.

```bash
cd runtime && make build && make run
```

## Why FluxRT

**A finished backend, not a framework.** A framework gives you a loop. FluxRT gives you the server, end-user auth, conversation storage, recovery after a crash, approvals, quotas, streaming and channels, together.

**Agents in a manifest.** Model, roles, sub-agents, tools and the actions that need a person's approval are declared in one file, kept in Git, reviewed and deployed like the rest of your code.

**Runs anywhere.** A recent Linux with cgroups v2, SQLite or Postgres. One VM is enough; Kubernetes is possible, never required.

**Fast by design.** Runs execute in goroutines, and no turn, message or tool call queries the database on the hot path. Sensitive operations run in a `bubblewrap` sandbox: no network, unprivileged user, only the workdir writable.

**Costs per customer.** The LLM and MCP gateway tracks quotas, tokens and keys per customer, agent and session: what a SaaS vendor has to bill back.

**Model-neutral.** Anthropic, OpenAI, Ollama or any OpenAI-compatible provider. Standard protocols: MCP for tools.

## Plug in your product

| Step | What your product does | Runtime interface |
|---|---|---|
| 1. Describe the agent | Model, instructions, skills, allowed tools, tools that need the user's approval | App manifest |
| 2. Hand over its tools | Exposes its own tools over MCP; the runtime calls them with the user's token, under the user's rights | MCP module |
| 3. Recognise its users | Exchanges the token from its identity provider for a runtime token scoped to its agents | OAuth token exchange |
| 4. Talk to the agent | Opens a conversation, sends messages, follows the answer as it streams | `/v1/conversations`, `/v1/events` (SSE, resumable by event id) |
| 5. Ask for approval | A sensitive action waits for the user's decision in the product's UI | `/v1/conversations/{id}/approvals` |
| 6. Go further | WhatsApp, Telegram or voice, knowledge base | Channels, knowledge |

Run the whole path on your machine with [Connect your product](runtime/examples/connect-your-product): a shop with its own users, its tools over MCP, an approval card and its own chat page. To start without an identity provider, `fluxrtd key create --agent <app_id>` gives an API key in one command.

## A taste of an app

```yaml
schema_version: 2

app:
  app_id: assistant
  name: Assistant
  version: "1.0.0"

runtime:
  mode: conversation
  direct_modules:
    - filesystem
    - bash
    - http

agents:
  - id: main
    role: worker
    brain:
      provider: openai
      backend: openai_compat
      model: gpt-4.1
      temperature: 0.3
      config:
        api_key: sk-your-key
        base_url: https://api.openai.com/v1
    system_prompt: |
      You are a helpful assistant with filesystem, shell, and HTTP tools.
```

Drop the manifest in, start the daemon, talk to your app. Extend with modules, skills, cron, RAG, channels, and more as you grow.

## Quick start

Runtime, gateway and dashboard on this machine, in one command (Docker):

```bash
./deploy/quickstart/up.sh
```

Then open http://127.0.0.1:8080, add a model provider, and talk to your agents
at http://127.0.0.1:8000. To build and run the runtime alone instead:

```bash
cd runtime
make tidy
make build
make run
```

Copy `runtime/config.example.yaml` to `runtime/config.yaml`, then tune ports, database, and workers.

Environment overrides use the `FLUXRT_` prefix and `__` for nesting:

```bash
FLUXRT_SERVER__PORT=9000
FLUXRT_DATABASE__URL=postgres://user:pass@localhost/fluxrt
```

## The CLI

`fluxrt` is the terminal client: it installs apps, manages their secrets and
chats with them, talking to the daemon over its HTTP API. It is its own Go
module in [`clients/cli`](clients/cli), and `make build` in `runtime/` does
**not** build it.

> `runtime/bin/fluxrt` is a different binary with the same name: the app
> developer tool (`lint`, `compile`, `inspect`). Use it to check a manifest:
> `runtime/bin/fluxrt lint my-app/app.yaml`.

Build it and put it on your `PATH`:

```bash
cd clients/cli
go build -o bin/fluxrt ./cmd/fluxrt
export PATH="$PWD/bin:$PATH"     # add to ~/.zshrc or ~/.bashrc to keep it
fluxrt --help
```

With the daemon running (`make run` in `runtime/`, in another terminal):

```bash
fluxrt status                              # is the daemon reachable?
fluxrt install ./my-app                    # a folder with app.yaml, or an archive
fluxrt secret set my-app OPENAI_API_KEY    # read in the manifest as {{secret.OPENAI_API_KEY}}
fluxrt chat my-app                         # chat in the terminal
```

Run `fluxrt install` again after raising `version` in the manifest to upgrade
an app. Other commands: `list`, `app-info`, `app-reload`, `enable`, `disable`,
`uninstall [--purge]`, `sessions`, `doctor`.

**Signing in.** A local daemon starts with authentication off (`auth.enabled:
false`): no login is needed, and any caller may install from a path on the
daemon's machine. When the daemon has authentication on, run `fluxrt login
--auth-url <your identity server>` (or set `FLUXRT_AUTH_URL`) first; installing
from a path is then reserved to administrators. The CLI finds the daemon on its
own; set `FLUXRT_URL` to point it at another one.

## How the repository is laid out

Three parts, each on its own, each with its own build and tests:

| Directory | What it is | Go module |
|---|---|---|
| [`runtime/`](runtime) | The agent runtime: the daemon `fluxrtd`, its workers, the app language, the built-in modules and the SDK (`runtime/pkg`). How it works inside: [runtime/ARCHITECTURE.md](runtime/ARCHITECTURE.md) | `github.com/fluxrt/fluxrt/runtime` |
| [`gateway/`](gateway) | The model gateway: providers, keys, quotas, usage and costs | `github.com/fluxrt/fluxrt/gateway` |
| [`dashboard/`](dashboard) | The gateway's web dashboard | (TypeScript) |

Around them: [`clients/`](clients) (the CLI), [`deploy/`](deploy) (the quickstart that starts all three), [`docs-site/`](docs-site) (the documentation). The runtime and the gateway import nothing from each other: they talk over HTTP.

## What ships in the runtime

- **fluxrtd**: the daemon that owns apps, sessions, and the HTTP / realtime surface
- **Workers**: LLM, embeddings, and general workers as separate processes next to the daemon
- **CLI**: operate the runtime from the terminal
- **Modules**: filesystem, shell, HTTP, MCP, memory, RAG, cron, workspace, and more
- **Middleware**: secrets masking, retries, and a composable request pipeline
- **SDK (`runtime/pkg/`)**: write your own modules and middleware in Go

## Deploy

FluxRT is a multi-process system. The daemon resolves workers beside its own binary, so keep the bundle together.

```bash
make -C runtime dist               # Linux / macOS / CI  -> runtime/dist/fluxrt-<version>/
```

```powershell
pwsh runtime/scripts/package.ps1   # Windows amd64 bundle (+ zip)
```

Install as a service: `deploy/systemd/fluxrtd.service` and
`deploy/systemd/fluxrt.env.example` are a starting point for Linux; or, from an
elevated shell:

```bash
fluxrtd -config /etc/fluxrt/config.yaml install
fluxrtd start
fluxrtd status
fluxrtd stop
fluxrtd uninstall

fluxrtd run    # foreground (dev)
```

## Support and services

The software is the same for everyone. The team that writes it offers support with a service commitment, assisted deployment, training, security and compliance audits, and custom development contributed back to this repository. Certified partner programme for integrators and sovereign clouds.

## Community

- [CONTRIBUTING.md](CONTRIBUTING.md): how to build, test and propose a change.
- [GOVERNANCE.md](GOVERNANCE.md): areas, roles, how decisions are made. [MAINTAINERS.md](MAINTAINERS.md) lists who holds them.
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) applies everywhere in the project.
- Vulnerabilities are reported privately: [SECURITY.md](SECURITY.md).

## License

Free to use, embed and modify in your own products, commercial ones included. The runtime and the gateway are under the [Functional Source License (FSL-1.1-ALv2)](LICENSE): the one thing it reserves is offering FluxRT as a competing agent runtime or hosted service, and each version becomes Apache-2.0 two years after release. The module SDK, the clients, the dashboard and the examples are [Apache-2.0](pkg/LICENSE). [LICENSING.md](LICENSING.md) answers the usual questions; [NOTICE](NOTICE) lists third-party components.
