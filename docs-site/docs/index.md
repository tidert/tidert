---
id: index
title: FluxRT Documentation
slug: /
---

# FluxRT

Build AI agent apps in YAML. You declare agents, tools, security,
and UI; FluxRT runs them.

```yaml title="hello.yaml"
app:
  app_id: hello
  name: "Hello"

agents:
  - id: assistant
    role: assistant
    brain:
      provider: ollama
      model: qwen25-7b-gpu:latest
      backend: openai_compat
      config:
        base_url: http://localhost:11434/v1
        api_key: ollama
    system_prompt: "Reply with exactly one word: pong."
```

```bash
fluxrt install hello.yaml
fluxrt chat hello
# -> pong
```

Use the copy button on code blocks to paste examples into your
own files.

**Plug in your product:** [Connect your product](https://github.com/fluxrt/fluxrt/tree/main/runtime/examples/connect-your-product),
then [Plug in your interface](api/api-your-interface.md).

---

## Where to start

1. [Install](/docs/install) FluxRT on your machine.
2. Follow the [Tutorial](/docs/tutorial/) from hello-world to a
   production-shaped app.
3. Keep [Language](/docs/language/) open while you edit YAML.
4. Look up tools in [Module reference](/docs/reference/modules/).
5. Check [What you can use in app YAML](/docs/concepts/yaml-surface)
   when you are unsure a name still exists.

Practical recipes: [How-tos](/docs/howtos/). Sample shapes:
[Examples](/docs/examples/).

---

## The app YAML

A FluxRT app is one YAML file (or a small bundle directory).
The usual top-level blocks:

| Block | Purpose | Reference |
|-------|---------|-----------|
| `app:` | Identity (id, name, version, …). | [App config](language/02-app-config.md) |
| `runtime:` | Mode, turns, timeouts, hooks. | [App config](language/02-app-config.md) |
| `agents:` | Brains, prompts, multi-agent roles. | [Agents](language/03-agents.md) |
| `tools:` | Modules, capabilities, channels. | [Tools](language/04-tools.md) |
| `security:` | Behavior profile, credential schema. | [Security](language/11-security.md) |
| `ui:` | Greeting, workspace pane, widgets. | [Client UI](language/44-client-manifest.md) |
| `dev:` | Variables, skills, local helpers. | [Bundle / skills](language/38-bundle-namespaces.md) |
| `flow:` | Optional fixed pipelines. | [Flows](language/07-flows.md) |

Also valid when you need them: `context`, `documents`, `docs`,
`templates`, `requirements`.

Validate any file by installing it - the daemon compiles the
YAML server-side and reports diagnostics if anything's wrong,
so there's no separate dry-run step needed:

```bash
fluxrt install path/to/app.yaml
```

---

## Documentation scope

These docs explain **how to write FluxRT applications in YAML**.
They are not an internal handbook of the runtime process or its
HTTP surface. Stay on Language, Tutorial, Modules, and Concepts
above.
