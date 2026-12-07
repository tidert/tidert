---
id: install
title: Install
sidebar_label: Install
sidebar_position: 0
---

# Install

The runtime is one Go program and its workers. Run it from the repository,
on Linux or macOS, with Go 1.27 or Docker.

## With Docker: runtime, gateway and dashboard

```bash
git clone https://github.com/fluxrt/fluxrt.git
cd fluxrt/deploy/quickstart
./up.sh
```

On this machine only:

| | |
| --- | --- |
| Runtime | `http://127.0.0.1:8000` |
| Model gateway | `http://127.0.0.1:8002` |
| Gateway dashboard | `http://127.0.0.1:8080`, signed in with `FLUXRT_GATEWAY_ADMIN_KEY` from `deploy/quickstart/.env` |

In the dashboard, add a provider and its key, then a model: the runtime's
agents reach it through the gateway. `docker compose down` stops everything;
the data stays in Docker volumes.

## From source

```bash
git clone https://github.com/fluxrt/fluxrt.git
cd fluxrt/runtime
make build
./bin/fluxrtd -config config.example.yaml run
```

`make build` puts the runtime, its workers and the `fluxrt` CLI in `runtime/bin/`. The gateway builds on its own in `gateway/`, its dashboard in `dashboard/`.
Every value of the config can come from the environment (`${NAME}`), so the
same file serves your laptop and your servers.

## Plug in your product

- [Connect your product](https://github.com/fluxrt/fluxrt/tree/main/runtime/examples/connect-your-product):
  a small shop with its own users, its tools over MCP, an approval card and
  its own chat page, running in a few minutes.
- [Plug in your interface](/docs/api/api-your-interface): what your screens
  send and the events they show.
- [Developer API](/docs/api/api-index): an API key in one command, or your
  users' own tokens.

## Write an agent

An agent is an `app.yaml`: its model, its instructions, its tools and the
actions that need a person's approval. Start with the
[Tutorial](/docs/tutorial/), then install it with `fluxrt install` and
talk to it with `fluxrt chat`.

## Related

- [YAML building blocks](/docs/concepts/yaml-surface)
- [Deployment](/docs/deployment/)
