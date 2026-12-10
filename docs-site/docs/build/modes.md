---
id: modes
title: Modes
sidebar_position: 9
---

# Modes

A mode changes how the agent works for a whole turn: extra instructions, the
tools it may use, its limits. A typical pair is *plan* (read and propose) and
*build* (make the changes).

```yaml
runtime:
  mode: conversation
  default_mode: plan
  agent_can_switch_mode: true
  modes:
    plan:
      label: Plan
      description: Read and propose, change nothing.
      system_prompt: Propose a plan. Do not change any file.
      tool_grants:
        - module: filesystem
          tools: [read, glob, grep]
    build:
      label: Build
      description: Make the changes.

tools:
  modules:
    filesystem: {}
```

| Field of a mode | What it does |
| --- | --- |
| `label`, `description` | Its name and what it is for; the agent reads them when it chooses a mode. |
| `system_prompt` | Added to the agent's prompt while the mode is on. |
| `tool_grants` | The only tools available in this mode (same form as a [permission rule](approvals.md)). Without it, the app's tools are unchanged. |
| `max_turns`, `timeout` | The turn's limits in this mode. |

| Field of `runtime` | What it does |
| --- | --- |
| `default_mode` | The mode a conversation starts in. |
| `agent_can_switch_mode` | Gives the agent a `change_mode` tool: it moves to another mode on its own, for instance from *plan* to *build* once the plan is agreed. |

The mode in force is chosen by `default_mode`, then by the agent when it may
switch. The developer API does not set a mode per conversation.
