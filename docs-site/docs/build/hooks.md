---
id: hooks
title: Hooks and middleware
sidebar_position: 10
---

# Hooks and middleware

Rules that run on every conversation, whatever the model decides: block a tool
in some cases, add an instruction at each turn, filter what users send.

## Hooks

A hook says: on this event, if this condition holds, do this.

```yaml
runtime:
  hooks:
    - id: no-writes
      on: tool_start
      condition: { type: tool_name, match: "filesystem.write" }
      action: { type: gate, allow: false, reason: "Writing files is turned off in this app." }

    - id: house-rules
      on: turn_start
      condition: { type: always }
      action: { type: inject_message, role: system, content: "Answer in French." }
```

The first hook refuses the call, and the agent reads the reason. The second
adds a system message at the start of every turn.

### Events

| `on` | When |
| --- | --- |
| `session_start`, `session_end` | A conversation begins or ends. |
| `turn_start` (also `user_prompt`) | A turn begins, after the user's message. |
| `turn_end` | A turn ends. |
| `tool_start` (also `pre_tool_use`) | Before a tool runs: the only event where `gate` and `transform_params` change the call. |
| `tool_end` (also `post_tool_use`) | After a tool ran: `transform_result` changes its result. |
| `stop` (also `pre_finish`) | The agent is about to end its turn. |
| `approval_request` | A call waits for approval. |
| `pre_compact` | Before the context is compacted. |
| `error` | The turn hit an error. |

### Conditions

| `type` | Holds when | Parameters |
| --- | --- | --- |
| `always`, `never` | Always, never | |
| `tool_name` | The tool's name matches | `match`: a name or a pattern (`filesystem.*`), or `tools`: a list |
| `tool_failed` | The tool ended in error | |
| `content_contains` | The content holds a word | `keyword` |
| `turn_count` | At this turn, or every N turns from it | `threshold`, `every` |
| `tool_calls`, `message_count` | At least this many tool calls, messages | `threshold` |
| `context_pressure` | The context fills more than this share of the window | `threshold` (0 to 1) |
| `error_type` | The error's type matches | `match` |
| `all_of`, `any_of`, `not` | Combines other conditions | |

### Actions

| `type` | What it does | Parameters |
| --- | --- | --- |
| `gate` | Lets the call run or refuses it | `allow`, `reason` |
| `inject_message` | Adds a message to the conversation | `content`, `role` (`user` by default, or `system`) |
| `transform_params` | Changes the tool call's parameters | `transformation`: the keys to set |
| `transform_result` | Changes the tool's result | `transformation` |
| `module_action` | Calls a tool, with the runtime's rights | `module`, `action`, and its parameters |
| `module_action_inject` | Calls a tool and adds its result as a message | as `module_action`, plus `role`, `prefix` |
| `compact_context` | Compacts the context now | |
| `log` | Writes a line in the runtime's log | `message`, `level` |
| `chain` | Runs several actions in order | |

| Other fields of a hook | What they do |
| --- | --- |
| `cooldown` | Seconds before the hook may fire again. |
| `max_fires` | How many times it may fire in a conversation. |
| `priority` | Order among hooks of the same event. |
| `enabled` | `false` keeps the hook without running it. |

An agent can carry its own `hooks`, with the same form, for itself only.

## Turn middleware

These act on every turn of the app, before the model is called and on the
answer it gives. Middleware that act on tool calls (`retry`, `timeout`,
`budget`…) are declared per module: [Tool middleware](tools.md#tool-middleware).

```yaml
runtime:
  middleware:
    - name: content_filter
      config:
        block_patterns: ["(?i)credit card number"]
        rejection_message: I can't help with card numbers.
    - name: response_filter
      config:
        max_length: 2000
        mask_secrets: true
```

| `name` | What it does | `config` |
| --- | --- | --- |
| `content_filter` | Stops the turn when the user's last message matches a pattern, and answers with the rejection message instead of calling the model | `block_patterns` (regular expressions), `rejection_message` |
| `mask_secrets` | Replaces passwords, API keys and tokens in the users' messages and in the answers | `patterns` (added to the built-in ones), `replacement` |
| `prompt_inject` | Adds a fixed instruction to the system prompt | `system`, `position` (`append` or `prepend`) |
| `response_filter` | Shortens answers over a length, and can mask secrets in them | `max_length`, `mask_secrets` |
