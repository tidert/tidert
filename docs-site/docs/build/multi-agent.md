---
id: multi-agent
title: Several agents
sidebar_position: 8
---

# Several agents

One agent can hand tasks to specialists: each has its own instructions, model
and tools, and returns its result to the agent that asked.

```yaml
agents:
  - id: coordinator
    role: coordinator
    delegate_to:
      - id: researcher
        instructions: Delegate any question that needs facts.
      - writer
    system_prompt: Answer the user. Delegate research and writing.

  - id: researcher
    role: specialist
    specialty: Finds facts and returns a short summary with sources.
    system_prompt: Answer the delegated task briefly.
    modules: [web]

  - id: writer
    role: specialist
    specialty: Writes the final text from a brief.
    system_prompt: Write clearly and briefly.

tools:
  modules:
    agent_spawn: {}
    web: {}
  capabilities:
    grant:
      - module: agent_spawn
      - module: web
```

The conversation starts with the first agent, or with `runtime.entry_agent`.

| Field | What it does |
| --- | --- |
| `role: coordinator` | With `delegate_to`, the agent is told who its specialists are and what each is for. |
| `delegate_to` | The agents it may start, each by id, or `{id, instructions}` to say when to use that one. |
| `specialty` | One line on the specialist: what the coordinator reads to choose it. |
| `agent_spawn` module | Gives the coordinator its `agent` tool. Declare it and grant it. |

`delegate_to` is enforced: a call to start an agent outside the list is
refused. Each specialist may have its own `brain`, a cheaper model for simple
work for instance, and its own `modules`.

## What the coordinator does

The `agent` tool starts specialists and collects their answers:

| To | Parameters |
| --- | --- |
| Start one | `agent`, `task`; `wait: true` to get its answer in the same call, `timeout` |
| Start several at once | `agents: [{agent, task}, …]` |
| Wait for runs started earlier | `run_id` or `run_ids`, with `wait: true` |
| List or cancel runs | `list: true`; `cancel: true` with `run_id` |

A run returns the specialist's answer with its `run_id`, its duration and its
number of model calls. Agents of one conversation also share notes with the
`kv` tool.

On your screen, the delegation is a `tool.call` and a `tool.result` of
`agent_spawn.agent`.

## Limits

- A specialist cannot start other agents: delegation is one level deep.
- `runtime.max_agent_depth` and `runtime.max_agents_per_session` in the
  runtime's configuration cap what one conversation may start.
