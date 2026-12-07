# Contributing to FluxRT

## Prerequisites

- Go 1.27.4+ (the version in `go.mod`)
- Make
- SQLite (dev) or PostgreSQL (production)

## Setup

```bash
git clone https://github.com/fluxrt/fluxrt.git
cd fluxrt/runtime                    # the gateway is in gateway/, its dashboard in dashboard/
cp config.example.yaml config.yaml   # tune ports + database
make tidy
make build
make run
```

## Find your way

[runtime/ARCHITECTURE.md](runtime/ARCHITECTURE.md) maps the code and the path of a message. Issues labelled `good first issue` are scoped for a first contribution.

## Branch & PR workflow

1. Fork the repo and create a branch from `main`.
2. Make focused, atomic commits.
3. Open a pull request against `main` with a clear description of what and why.
4. One approval required to merge.

## Code style

- Standard `gofmt` / `goimports` formatting.
- No comments unless the *why* is non-obvious.
- Table-driven tests preferred.
- Run `go vet ./...` and `go test ./...` before pushing.

## Adding a module

A module embeds `module.Base` from `runtime/pkg/module`, registers itself in an `init()` function and is compiled into the daemon by a blank import in `runtime/cmd/fluxrtd/main.go`. Follow [How to write a module](docs-site/docs/howtos/write-a-module.md); `internal/modules/decide/` is a short reference.

## Reporting bugs

A vulnerability is reported privately: see [SECURITY.md](SECURITY.md).

Open a [GitHub issue](https://github.com/fluxrt/fluxrt/issues) with steps to reproduce, the relevant config (sanitize secrets), and your OS + Go version.

## License and sign-off

Each directory is under the licence of its nearest `LICENSE` file: the runtime and the gateway under FSL-1.1-ALv2, the SDK (`runtime/pkg/`), the clients, the dashboard and the examples under Apache-2.0. [LICENSING.md](LICENSING.md) explains what each allows.

By contributing you agree that your contribution is licensed under the licence of the directory it changes.

Every commit carries a [Developer Certificate of Origin](https://developercertificate.org/) sign-off: you certify that you wrote the change or have the right to submit it. Add it with `git commit -s`, which appends:

```
Signed-off-by: Your Name <you@example.com>
```
