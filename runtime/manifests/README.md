# Module Manifests

Optional declarative YAML descriptors. The **FluxRT CLI and
daemon** prefer the live Go registry (`module.Default`) via
`catalog.RegistrySource` after blank-importing the real modules
(`cmd/fluxrt`, `cmd/fluxrtd`).

`manifests/*.yaml` is a secondary `DirSource` for offline /
legacy tooling. It is **not** the source of truth for what
`fluxrtd` ships today, and it can lag behind the Go modules.

## Source of truth

| Consumer | Catalog source |
|----------|----------------|
| `fluxrtd` | blank-imports + `RegistrySource` |
| `fluxrt lint` / `compile` | same as daemon |
| Docs | [daemon-surface](../docs-site/docs/concepts/daemon-surface.md) |

The Go modules live in `internal/modules/`; that folder is the list.

System / catalog-only ids include `memory`, `agent_spawn`,
`context_builder`, `channels` (see
`internal/application/compiler/catalog/system_modules.go`).

## Adding a custom module

1. **Go registration** - implement the module and
   `module.MustRegister(...)` in `init()`, then blank-import it
   from `cmd/fluxrtd` (and `cmd/fluxrt` so lint/compile agree).
2. **Optional YAML** - drop a descriptor here if you still want
   DirSource-based tools to see the module without importing Go.

If only a YAML manifest exists, the compiler may accept references
but the runtime will report "module not found" until a Go
implementation is registered.

## Regenerating manifests

Prefer regenerating from the live registry rather than editing
stale YAML by hand. Until that generator is wired, treat this
directory as advisory and trust `RegistrySource` + the daemon
surface doc.
