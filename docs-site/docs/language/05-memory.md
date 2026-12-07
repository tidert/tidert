---
id: memory
---

# Cognitive Memory

Session working memory: a goal, a task list, and durable facts.
`memory` is a **system catalog module**, built into the runtime
directly - there is no separate memory module to configure beyond
`tools.modules.memory: {}`.

## Tools (catalog)

| Action | Purpose |
|--------|---------|
| `memory.set_goal` | Set the session high-level goal. |
| `memory.remember` | Store a durable fact (typically aliased `Remember`). |
| `memory.task_create` | Add one plan step. |
| `memory.task_update` | Update a step status. |

```yaml
tools:
  modules:
    memory: {}
  capabilities:
    default_policy: auto
    grant:
      - module: memory
```

```json
{"name": "Remember", "arguments": {"content": "Prefer go test ./..."}}
```

Project-level durable notes are a separate feature - see
[Project memory](33-rules.md).

## Cross-references

- Module page: [memory](../reference/modules/memory.md)
- Context injection: [App Configuration](02-app-config.md)
