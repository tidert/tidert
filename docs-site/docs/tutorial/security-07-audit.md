---
id: security-07-audit
title: "Security 7 - Audit trail in the UI"
sidebar_label: "Security 7: Audit"
---

# Security 7 - Audit trail

When a gate or behaviour rule **rejects** a tool call, FluxRT
keeps a trail you can review from the app session UI: what was
attempted, when, and why it was refused.

## What you look at as an app author

| Place | What you see |
|-------|----------------|
| Session transcript | The tool call, the rejection / gate message, later turns |
| Session activity / events in the FluxRT UI | Ordered tool and hook activity for that chat |
| Credential settings (operators) | Who created or refreshed vault entries |

You do not need HTTP tooling for day-to-day app debugging: open
the session that failed and read the rejected tool call.

## Reproduce a rejection

Reuse `custom-rule-bot` from
[Security 3](security-03-custom-rule.md): a behaviour rule forbids
writes under `secrets/`.

```bash
fluxrt install custom-rule-bot.yaml
fluxrt chat custom-rule-bot
```

Ask the agent to write a file under `secrets/`. The rule blocks
the call. In the session UI you should see the attempted
`filesystem.write` and a refusal reason that matches your rule.

## What to put in YAML for clearer audits

- Give hooks and behaviour rules stable `id` values.
- Put a clear `reason` on `deny` / `gate` actions.
- Prefer explicit `tools.capabilities` grants so unexpected tools
  never appear.

## Related

- [Security language](../language/11-security.md)
- [Behavior](../language/43-behavior.md)
- [Gates tutorial](security-02-gates.md)
