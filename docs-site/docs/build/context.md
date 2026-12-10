---
id: context
title: Context and memory
sidebar_position: 7
---

# Context and memory

A conversation can run for hours and hundreds of tool calls. The runtime keeps
what the model sees inside its context window, without losing anything from
the conversation itself.

## Compaction

:::warning Direct calls: declare the model's window
The runtime learns a model's context window from the gateway's catalog. When
an agent calls its provider directly, declare the window in
`brain.context.max_tokens`; without it, compaction cannot run, and the runtime
logs a warning saying so.

```yaml
brain:
  model: gpt-4.1
  context:
    max_tokens: 1000000
```
:::

When the conversation fills a share of the model's window
(`compression_trigger`, 95 % by default), the runtime replaces the older part
with a summary and keeps the most recent messages as they are. The summary is
prepared in the background, so the turn does not wait for it. The stored
conversation is never changed: your screen still reads every event.

```yaml
runtime:
  context:
    strategy: summarize        # or truncate: drop the older part, no summary
    compression_trigger: 0.8   # compact at 80 % of the window
    keep_recent: 8             # messages kept as they are (6 by default)
```

| Key | What it does |
| --- | --- |
| `auto_compact` | `false` turns compaction off: the context then grows until the provider refuses it. |
| `strategy` | `summarize` (default) or `truncate`. |
| `compression_trigger` | The share of the window that starts a compaction, from 0 to 1. |
| `keep_recent` | How many recent messages are never summarized. |
| `max_tokens` | The model's context window, when the gateway's catalog does not give it (always for direct calls). |
| `output_reserved` | Tokens kept free for the answer. |
| `summary_max_tokens` | The length of the summary. |
| `summary_brain` | Another model for the summaries, e.g. a cheaper one; same form as a [brain](models.md). |

These keys go under `runtime.context` for the whole app, or under an agent's
`brain.context` for one agent; the agent's values win.

## Long tool results

Old tool results, often long JSON or files, are shortened in the model's view:
the most recent stay whole, older ones keep their beginning and end. The
agent's reasoning and the calls themselves stay intact.

| Key (in `context`) | What it does |
| --- | --- |
| `obs_keep_recent` | How many recent tool results are kept whole. |
| `obs_min_chars` | Only results at least this long are shortened. |
| `obs_head_chars`, `obs_tail_chars` | How much of a shortened result is kept, at the start and at the end. |

## Working memory

Declare the `memory` module to give the agent a memory that survives
compaction:

```yaml
tools:
  modules:
    memory: {}
```

| Tool | What the agent does with it |
| --- | --- |
| `memory.set_goal` | Sets the conversation's objective, shown to it on every turn. |
| `memory.remember` | Keeps a fact it will need later: a finding, a path, a decision. Secrets are redacted. |
| `memory.task_create`, `memory.task_update` | Lays out a plan of steps and marks each one in progress, done or blocked. |

The plan also lets an interrupted turn resume where it stopped. Your screen
sees the plan as the `tool.call` events of `memory.task_create` and
`memory.task_update`, and can show it as a checklist.
