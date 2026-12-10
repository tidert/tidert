---
id: skills
title: Instructions and skills
sidebar_position: 3
---

# Instructions and skills

An agent follows two kinds of instructions: the ones it always has (its system
prompt), and skills, procedures written in markdown that it reads when a task
needs them.

## The system prompt

```yaml
agents:
  - id: main
    role: worker
    system_prompt: |
      You are the assistant of a small online shop.
      Answer in one or two short sentences, in the customer's language.
```

A long prompt can live in its own file, merged into `system_prompt` when the
app is installed:

```yaml
agents:
  - id: main
    role: worker
    instructions:
      file: instructions/main.md
```

## Skills

A skill is a markdown file in the app's folder, declared under `dev.skills`:

```text
my-app/
├── app.yaml
└── skills/
    └── release-notes.md
```

```yaml
dev:
  skills:
    - command: /release-notes
      description: Write the release notes of a version
      path: skills/release-notes.md
```

| Field | What it is |
| --- | --- |
| `command` | The skill's name, with or without the leading `/`. |
| `description` | One line: what the skill is for. The agent reads it to decide when to use the skill. |
| `path` | The file, relative to the app's folder. Installing the app fails when the file is missing. |

The file is read when the skill is used, not when the app is installed.

### The agent uses a skill when it needs one

An app with skills gives its agents a `use_skill` tool. The agent sees the
list of skills with their descriptions, and calls `use_skill` with a
skill's name when the task matches. The tool returns the file's content, its
description, and `dir`, the folder of the skill file: files the skill refers
to are read from there.

```json
{
  "command": "/release-notes",
  "description": "Write the release notes of a version",
  "content": "# Release notes\n\n1. List what changed for users.\n..."
}
```

Your screen sees it as any tool: a `tool.call` and a `tool.result` named
`context_builder.use_skill`.

### Always load a skill for an agent

List skills in an agent's `capabilities`: their content is added to that
agent's prompt on every turn, without a call.

```yaml
agents:
  - id: reviewer
    role: worker
    capabilities: [release-notes, house-style]
```

A name is looked up in `dev.skills` first, then as `skills/<name>.md`, then as
`skills/<name>/SKILL.md`. The last form keeps a skill's own files beside it.

### Apply a skill to one message

Your product can ask for skills on one message: their content is given to the
agent for that turn.

```bash
curl http://127.0.0.1:8000/v1/conversations/$ID/messages \
  -H "Authorization: Bearer $KEY" -H "Runtime-User: alice" \
  -H "Content-Type: application/json" \
  -d '{"content":"Notes for v0.1.0","focus":{"skills":["release-notes"]}}'
```

A typical screen offers its skills as buttons or as `/commands` in its input,
and sends the chosen one in `focus.skills`.
