#!/usr/bin/env bash
#
# pgo-capture-rebuild.sh — capture a CPU profile against a running
# gateway under realistic load, drop it next to cmd/gateway/main.go,
# then rebuild the binary with -pgo=auto so the Go compiler can use
# the profile to inline + reorder the hot path. Typical real-world
# win: +5-15 % throughput at zero source change.
#
# Pre-reqs:
#   - gateway-go running with FLUXRT_GATEWAY_PPROF=1
#   - your real workload (or the load harness) hitting it
#   - Go 1.21+ in PATH
#
# Usage:
#   ./tools/loadtest/pgo-capture-rebuild.sh             # 60s capture, default
#   ./tools/loadtest/pgo-capture-rebuild.sh 120         # 120s capture
#   ./tools/loadtest/pgo-capture-rebuild.sh 60 http://prod.gateway:8002

set -euo pipefail

DURATION="${1:-60}"
GATEWAY="${2:-http://127.0.0.1:8002}"
OUT="cmd/gateway/default.pgo"

cd "$(dirname "$0")/../.."

if [[ ! -d cmd/gateway ]]; then
    echo "ERROR: must be run from the gateway-go repo root" >&2
    exit 1
fi

echo "==> capturing ${DURATION}s CPU profile from ${GATEWAY}..."
echo "    (make sure load is hitting the gateway during this window)"

# Backup existing profile so we can roll back if PGO regresses.
if [[ -f "${OUT}" ]]; then
    cp "${OUT}" "${OUT}.bak"
    echo "    existing profile backed up to ${OUT}.bak"
fi

curl -s --fail "${GATEWAY}/debug/pprof/profile?seconds=${DURATION}" -o "${OUT}"
echo "==> profile captured: $(ls -lh "${OUT}" | awk '{print $5}')"

echo "==> rebuilding with PGO..."
# -trimpath + -ldflags="-s -w" = production-grade release flags.
# -pgo=auto reads cmd/gateway/default.pgo automatically (Go 1.21+).
go build \
    -pgo=auto \
    -trimpath \
    -ldflags="-s -w" \
    -o gateway-go-pgo \
    ./cmd/gateway

echo "==> rebuilt: $(ls -lh gateway-go-pgo | awk '{print $5}')"
echo ""
echo "Next steps:"
echo "  1. Smoke-test the PGO binary:  ./gateway-go-pgo --help"
echo "  2. A/B benchmark vs the old:   ./tools/loadtest/cmd/compare/... (target the two binaries)"
echo "  3. If PGO wins, replace:       mv gateway-go-pgo gateway-go"
echo "  4. If PGO regresses, rollback: mv cmd/gateway/default.pgo.bak cmd/gateway/default.pgo && rebuild"
echo ""
echo "Commit cmd/gateway/default.pgo so CI builds get the same PGO benefit."
