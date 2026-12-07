# Profile-Guided Optimization (PGO)

Go 1.21+ ships a feedback-driven compiler. Feed it a real CPU profile
from a production workload and it inlines + reorders the hot path more
aggressively. Typical real-world wins on networked services: **+5 % to
+15 %** throughput, **0** source changes.

## Capturing a profile

The gateway exposes `pprof` via the standard runtime hooks (already
mounted under `/metrics` for Prometheus; CPU profile is on a separate
debug endpoint when `FLUXRT_GATEWAY_PPROF=1` is set).

```bash
# 1. Run the gateway under a realistic workload (load test, mirrored
#    prod traffic, etc.) for at least 30 s with profiling enabled.
FLUXRT_GATEWAY_PPROF=1 ./gateway-go &

# 2. Capture 60 s of CPU profile.
curl -o cpu.pprof http://localhost:8002/debug/pprof/profile?seconds=60

# 3. Drop the profile next to the cmd/gateway main.go so the Go
#    toolchain picks it up automatically.
mv cpu.pprof cmd/gateway/default.pgo
```

## Building with PGO

```bash
# `-pgo=auto` (Go 1.21+ default) reads cmd/gateway/default.pgo if
# present. If absent, the build behaves exactly like a normal build.
go build -pgo=auto -o gateway-go ./cmd/gateway

# Explicit form (also Go-version-agnostic):
go build -pgo=cmd/gateway/default.pgo -o gateway-go ./cmd/gateway
```

The compiler prints lines like `profile: matched X functions` during
the build — non-zero means PGO actually applied.

## Refreshing the profile

The profile slowly goes stale as the workload changes. Re-capture every
few weeks (or after a major feature lands that shifts the hot path).
The git-tracked `default.pgo` is a binary blob — commit a fresh one
when you re-capture.

## Verifying gains

Run an A/B benchmark between the PGO and non-PGO binary on the same
workload. The `internal/routing` and `internal/server/middleware`
benchmarks already in this repo are a good base; for end-to-end use
the `tools/load-test/` scripts (TBD).
