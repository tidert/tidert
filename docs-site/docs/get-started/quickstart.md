---
id: quickstart
title: Quickstart
sidebar_position: 2
---

# Quickstart

Your first agent, then your first conversation with it from the terminal and
from the API. Five minutes, with the runtime [installed](install.md) and a key
for any OpenAI-compatible API (OpenAI, OpenRouter, Ollama…).

## 1. Give the runtime your model key

The runtime reads the key from its environment, and passes it only to the apps
its configuration allows. Add this to `~/.fluxrt/config.yaml`:

```yaml
apps:
  env:
    allow: [OPENAI_API_KEY]
```

Then start the runtime with the key, and leave it running:

```bash
export OPENAI_API_KEY=sk-...
fluxrtd -config ~/.fluxrt/config.yaml run
```

The example configuration already turns the developer API on
(`public_api.enabled`). Every setting can also come from the environment:
`FLUXRT_` then the path, with `__` between levels (`server.port` →
`FLUXRT_SERVER__PORT`).

## 2. Describe an agent

An agent lives in a folder with its `app.yaml`. Save this as
`my-app/app.yaml`:

```yaml
schema_version: 2

app:
  app_id: my-app
  name: My App
  version: "0.1.0"

runtime:
  mode: conversation

agents:
  - id: main
    role: worker
    brain:
      provider: openai
      backend: openai_compat
      model: gpt-4.1
      config:
        api_key: "{{env.OPENAI_API_KEY}}"
        base_url: https://api.openai.com/v1
      context:
        max_tokens: 1000000
    system_prompt: You are a helpful assistant. Be concise.
```

`{{env.OPENAI_API_KEY}}` reads the key the runtime was given: the file holds no
secret, and every user of the agent runs on it. For another provider, change
`base_url` and `model` (Ollama: `http://localhost:11434/v1` and a model you
have pulled). `context.max_tokens` is the model's context window: the runtime
needs it to keep long conversations inside it. To route models through the
gateway instead, see [Models](../build/models.md).

## 3. Install it

```bash
fluxrt install ./my-app
```

`fluxrt install` sends the folder to the runtime, which compiles the manifest
and refuses it with a precise message when something is wrong.

## 4. Talk to it

```bash
fluxrt chat my-app
```

## 5. Talk to it from your product

Your product talks to the agent over the API. Create a key that can reach this
agent; it is printed once:

```bash
fluxrtd -config ~/.fluxrt/config.yaml key create --agent my-app
```

Open a conversation for one of your users (`Runtime-User` names them) and wait
for the answer:

```bash
curl http://127.0.0.1:8000/v1/conversations \
  -H "Authorization: Bearer $KEY" -H "Runtime-User: alice" \
  -H "Content-Type: application/json" \
  -d '{"agent":"my-app","message":"Say hello in three words.","wait":30}'
```

`wait: 30` holds the request until the agent has answered, for 30 seconds at
most: the response holds the conversation `id` and the reply. Without `wait`,
the request returns at once and the answer comes through the conversation's
events. To watch it being written, ask for a stream instead:

```bash
curl -N http://127.0.0.1:8000/v1/conversations \
  -H "Authorization: Bearer $KEY" -H "Runtime-User: alice" \
  -H "Content-Type: application/json" \
  -d '{"agent":"my-app","message":"Count to five.","stream":true}'
```

A screen follows the answer the same way: [Plug in your interface](../integrate/your-interface.md).

## Next

- [Connect your product](connect-your-product.md): your users, your tools over
  MCP and an approval card, on your machine.
- [Build your agent](../build/app.md): models, instructions, skills, tools.
