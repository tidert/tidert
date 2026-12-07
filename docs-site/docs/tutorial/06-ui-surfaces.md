---
id: tutorial-06-ui
title: "6. UI surfaces"
sidebar_label: "6. UI surfaces"
---

So far the agent has been a chat-only thing. In this step you give
it a **workspace pane**: a side panel the client mounts while the
agent writes real files with the `filesystem` module. FluxRT
apps such as LaTeX, Univer, and Craft use the same shape.

Two pieces:

- The `filesystem` module exposes file tools (`read`, `write`,
  `edit`, `glob`, `grep`, `delete`, ...).
- The `ui.workspace` block tells the client how to render the
  pane (renderer mode, entry file, position, width).

Optional: grant the `preview` **module** (`inspect`, `snapshot`) when the
agent should *see and drive* the pane. This is separate from showing the
Preview **tab** (that is `preview` in `ui.workspace.shown_views`, and the
build is auto-served — see [Auto-served Preview pane](../deployment/cloud-preview.md)).
The module grant does not make the tab appear, and the tab does not require
the module.

The Go `workspace` module is different: it is the Git / revision
toolkit (`baseline`, `changes`, `diff`, `approve`, ...), not a
virtual in-memory filesystem.

## Prerequisites

Same daemon and credential as the previous tutorials.

## The YAML

Save this as `workspace-bot.yaml`:

```yaml title="app.yaml"
app:
  app_id: workspace-bot
  name: Workspace Bot
  version: "1.0"

runtime:
  mode: conversation
  workdir_mode: auto
  max_turns: 6
  timeout: 90

agents:
  - id: main
    role: assistant
    brain:
      provider: deepseek
      model: deepseek-chat
      backend: openai_compat
      credential:
        ref: deepseek_main
        scope: per_user
        provider: deepseek
      config:
        api_key: "{{env.DEEPSEEK_API_KEY}}"
        base_url: https://api.deepseek.com/v1
      temperature: 0
      max_tokens: 512
    system_prompt: |
      You write files with filesystem.write / edit. After every
      file you write, reply with one short confirmation line
      naming the file you wrote.

tools:
  modules:
    filesystem:
      config:
        workspace: "."
    preview: {}
  capabilities:
    default_policy: block
    grant:
      - module: filesystem
        actions: [write, read, edit, glob, grep, delete]
      - module: preview
        actions: [inspect, snapshot]

ui:
  workspace:
    render_mode: code
    entry_file: README.md
    title: Workspace Bot
    position: right
    width_pct: 60
  greeting: "Ask me to scaffold a project; I'll write files into the workspace pane."
```

Three things changed vs the previous tutorials.

The capability block is **deny-by-default** with explicit grants.
This is the canonical production shape: name only the actions the
agent actually needs. Auto-policy is fine for tutorials but you
want something tighter for live apps.

The `ui.workspace` block tells the client to mount the pane on the
right at 60 % width with the `code` renderer (other choices: `react`,
`html` for live previews, `slides`, `markdown`, `latex`, `builder`,
`auto`).

## Deploy and chat

```bash
fluxrt install workspace-bot.yaml
fluxrt chat workspace-bot
```

When you chat in the daemon's UI, the workspace pane appears on
the right and the agent's writes stream live into it.

## Live transcript

Sample shape (exact wording depends on the model):

```text
> Create README.md that says hello

Wrote README.md.
```

The pane shows `README.md` with the new content.

## Widgets (optional)

Workspace files are one surface; **widgets** are another. Where
the workspace is "files the agent writes", widgets are static UI
trees declared in the app manifest and mounted via `ui.slots`
(`header`, `sidebar_left`, `sidebar_right`, `footer_left`,
`footer_right`).

The simplest example - a status card:

```yaml
ui:
  widgets:
    inline:
      status_card:
        tree:
          type: card
          children:
            - { type: text, text: "Status" }
            - { type: text, text: "All systems normal" }
  slots:
    footer_left:
      kind: inline
      ref: status_card
```

These trees render as declared - there's no live data binding on
this path, and `button` / `link` / `icon_button` nodes render as
inert placeholders, not clickable controls. For content that reacts
to a specific tool call or message (`{{tool.result.X}}`,
`{{tool.status}}`, ...) or a real clickable action, use
`ui.tool_renderers` / `ui.message_actions` instead - see the
[client manifest reference](../language/44-client-manifest.md) for
both. Preview tools are `inspect` and `snapshot`.

## When to use which

- **`ui.workspace` + `filesystem`** - the agent produces files
  (code, docs, slides, static sites).
- **Widgets** - interactive forms / panels when your client
  supports them.
- **`preview`** - inspect / snapshot a live preview surface.
- **`workspace` module** - Git baseline / approve / reject flows,
  not file I/O.

Next: [7. Deploying](07-deploying.md) - hardening, credentials
vault, and the production checklist.
