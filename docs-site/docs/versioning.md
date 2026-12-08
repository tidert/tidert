---
id: versioning
title: Versioning and stability
---

# Versioning and stability

FluxRT ships under semantic versioning at the release level
and an explicit YAML language version (`schema_version`).

## YAML schema version

The FluxRT YAML language has one shape today: the block layout
documented in [Language](language/) (`app:`, `runtime:`, `agents:`,
`tools:`, ...). `schema_version: 2` is accepted as a forward-compat
marker on that shape - the compiler parses the field but doesn't
branch on its value; there's no older flat shape it falls back to
and nothing to auto-detect. Set it anyway so files are ready for
whatever `schema_version: 3` eventually changes.

### What "frozen" means (schema v2)

For the lifetime of `schema_version: 2`:

- **No required field is added.** Every existing YAML keeps
  parsing without modification.
- **No required field is removed.** Every field documented under
  [Language](language/) keeps doing what it did.
- **No field type is narrowed.** A field that accepts a string
  today won't reject the same string after an upgrade.
- **Default values are stable.** If a field's default changed, the
  daemon would emit a deprecation warning and honour the previous
  default for at least one minor release.

### What CAN change

- **New optional fields.** A new YAML key under any block, with a
  safe default, can land in any release.
- **New modules.** New entries are added to `tools.modules.<id>`.
  Existing modules don't go away without deprecation.
- **New `runtime.mode` values.** Adding modes is backward-compat;
  removing is not.
- **New CLI sub-commands.** `fluxrt ...` grows over time.
- **Internal implementation.** Everything inside the daemon -
  the SQL schema, the IPC protocol between worker and child
  processes, the cache file layout - is internal and may change
  in any release.

### Deprecation policy

A field deprecated in `1.X.0` continues to work and emit a
warning. It is removed no sooner than `1.(X+2).0`. Deprecations
are listed in the release notes published with each minor.

## Daemon version

The daemon's own version follows SemVer (`MAJOR.MINOR.PATCH`).
This page covers the YAML language contract above; the daemon's
internal HTTP routes and process internals aren't part of these
docs (they're not a documented public surface).

## Schema version field

The optional `schema_version` declaration at the top of a YAML
file is a *forward-compat* signal:

```yaml
schema_version: 2
```

Setting it doesn't change what the compiler accepts - it's a
forward-compat marker, nothing more. New apps should still set it.

## Root-level aliases

Two flat root keys are still accepted directly - `modules:` and
`capabilities:`, folded into `tools.modules` / `tools.capabilities`
at compile time. Nothing else at the root is aliased: any other
flat top-level key (an old `execution:`, `channels:`, `behavior:`,
...) is an unknown-key compile error, not a silent reshape. See
[App Configuration → Top-level blocks](language/02-app-config.md#top-level-blocks-appdefinition)
for the two real aliases in full.

## Feature gates

A feature that is not stable yet sits behind a gate. Its level sets the default:

| Level | Default | Promise |
|---|---|---|
| Experimental | off | None: it may change or disappear in any release |
| Beta | on | Behaviour may still change; each change is in the release notes |
| Stable | on, cannot be turned off | No breaking change outside a major version |
| Deprecated | off | Removed in the next release |

Turn a gate on or off in the daemon's configuration file:

```yaml
features:
  parallel_planning: true
```

or with an environment variable, which wins over the file:

```
FLUXRT_FEATURES__PARALLEL_PLANNING=true
```

A name the daemon does not know stops it at start, with the list of the gates it has. At start the daemon logs every
gate that is on and not stable.

### Gates in this release

| Gate | Level | Since | Owner | What it does |
|---|---|---|---|---|

This release has no gate.

## Module API

Each module exposes a name, a description, and a set of actions
(each with its own param schema and risk level) that becomes part
of the `schema_version: 2` contract once published. Anything a
module doesn't expose as an action is free to change between
releases.
