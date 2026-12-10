---
id: models
title: Models
sidebar_position: 2
---

# Models

Each agent has a `brain`: the model it thinks with, and how the runtime
reaches it.

```yaml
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
      temperature: 0.3
      max_tokens: 4096
      reasoning_effort: medium
      fallback:
        provider: openai
        backend: openai_compat
        model: gpt-4.1-mini
        config:
          api_key: "{{env.OPENAI_API_KEY}}"
          base_url: https://api.openai.com/v1
```

## Where the call goes: direct or through the gateway

The runtime's configuration decides, for all apps:

| | Direct | Through the gateway |
| --- | --- | --- |
| When | `workers.llm.gateway_url` is empty (the default) | `workers.llm.gateway_url` points to your [gateway](../gateway/index.md) (the Docker quickstart does) |
| Who holds the provider key | The app: `config.api_key` | The gateway: keys are added in its dashboard |
| `model` | The provider's model id | A model you added in the gateway |
| What you also get | | Routing and fallback between providers, tokens and cost counted per user, quotas |

**Direct.** Give the key with `{{env.NAME}}`: the runtime reads it from its
own environment, and only for the names its configuration allows
(`apps.env.allow: [OPENAI_API_KEY]`). Every user of the agent then runs on that
key, and the file holds no secret. Any OpenAI-compatible server works with
`backend: openai_compat` and its `base_url` (OpenAI, OpenRouter, Together,
vLLM, Ollama at `http://localhost:11434/v1`).

**Through the gateway.** Keep `provider: openai` and `backend: openai_compat`,
name a model of the gateway, and put any value in `config.api_key`: the
compiler requires one, and the gateway path does not use it.

```yaml
brain:
  provider: openai
  backend: openai_compat
  model: support-default
  config:
    api_key: gateway
```

The runtime sends each call with a short-lived
token for the user (`auth.gateway_tokens`), so the gateway knows whose usage it
counts. An app that must keep calling its provider directly on such a runtime
says so with `runtime.locked.byok: true` ("bring your own key").

## The brain's settings

| Field | What it does |
| --- | --- |
| `provider` | The provider's name (`openai`, `anthropic`, `deepseek`, `ollama`…). It names the vendor; it is not checked against a list. |
| `backend` | The protocol: `openai_compat` (most providers, local servers, the gateway), `anthropic`, or `github_copilot`. |
| `model` | The model id. |
| `config.api_key`, `config.base_url` | The key and the server, for a direct call. |
| `temperature`, `top_p`, `max_tokens` | Sampling and the length of an answer. |
| `reasoning_effort` | Sent to the provider as is (`minimal`, `low`, `medium`, `high` for OpenAI's reasoning models; other providers have their own values). |
| `timeout` | Seconds one call may take. |
| `vision`, `image_detail` (`auto`, `low`, `high`), `max_images_per_turn` | Images in the conversation: whether the model receives them, at which detail, how many per turn. |
| `context` | The context window (`max_tokens`: declare it for a direct call) and how it is compacted: [Context and memory](context.md). |
| `fallback` | A second brain, see below. |
| `attribution` | Send the app, session and agent ids with a direct call too (they are always sent to the gateway). |

## Fallback to a second model

`fallback` is a complete second brain. The turn moves to it, until the end of
that turn:

- at once, when the provider refuses for billing (no credit, quota spent);
- after two retries, when the provider keeps refusing (rate limit, overload,
  outage).

## Let your users choose the model

Name the other models an agent may run on:

```yaml
brain:
  model: gpt-4.1
  models: [gpt-4.1-mini, o4-mini]
```

A conversation then picks one when it starts:

```bash
curl http://127.0.0.1:8000/v1/conversations -H "Authorization: Bearer $KEY" \
  -H "Runtime-User: alice" -H "Content-Type: application/json" \
  -d '{"agent":"my-app","model":"gpt-4.1-mini","message":"Hello","wait":30}'
```

Direct, the model must be the brain's `model` or one of its `models`. Through
the gateway, it can be any model the gateway serves.

With `runtime.model_follows_app: true`, conversations that did not pick a
model follow the app's model when you install a new version of the app.

## Image and video agents

An agent with `kind: image` or `kind: video` generates media instead of text:
its `model` is an image or video model, and the prompt is the conversation's
last message. Image generation goes through the gateway; video generation goes
through the gateway, or direct when the app brings its own key.

```yaml
agents:
  - id: illustrator
    role: worker
    brain:
      provider: openai
      backend: openai_compat
      kind: image
      model: gpt-image-1
      config:
        api_key: gateway
```
