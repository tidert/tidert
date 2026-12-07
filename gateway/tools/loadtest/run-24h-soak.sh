#!/usr/bin/env bash
#
# run-24h-soak.sh — kick off a 24h sustained-load soak against the
# gateway running on this host. Designed for the Linux VPS post-
# deploy; not great on the dev Windows machine because (a) the LB
# routes are different and (b) you don't want to hold the box hostage
# for a full day.
#
# What it does:
#   1. Starts the mock upstream (background, in this terminal's
#      process group)
#   2. Starts the soak monitor (scrapes pprof every 60s, writes CSV)
#   3. Starts the harness (1000 rps sustained for 24h)
#   4. tail -f's the monitor log so you see live progress
#
# All processes are children of THIS script. Ctrl-C kills everything
# cleanly (the script traps EXIT and tears down the children).
#
# Pre-reqs on the host:
#   - gateway-go is running (systemd or otherwise) and the mock-route
#     SQL has been applied (see tools/loadtest/cmd/setup)
#   - The gateway is reachable on http://127.0.0.1:8002
#   - FLUXRT_GATEWAY_PPROF=1 was set in the gateway's env so the
#     monitor can scrape heap/goroutine endpoints
#
# Usage:
#   ./tools/loadtest/run-24h-soak.sh
#
# Custom duration / rate:
#   DURATION=12h RPS=500 ./tools/loadtest/run-24h-soak.sh

set -euo pipefail

DURATION="${DURATION:-24h}"
RPS="${RPS:-1000}"
CONCURRENCY="${CONCURRENCY:-500}"
GATEWAY="${GATEWAY:-http://127.0.0.1:8002}"
MOCK_PORT="${MOCK_PORT:-9001}"
OUT_DIR="${OUT_DIR:-./loadtest-results/soak-$(date +%Y%m%d-%H%M%S)}"

# Resolve the gateway-go repo root from this script's location so we
# can find the prebuilt harness/mock/monitor binaries next to it.
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

mkdir -p "${OUT_DIR}"

# Track child PIDs so the trap can take them down cleanly.
declare -a CHILDREN=()

cleanup() {
    echo ""
    echo "==> tearing down soak children..."
    for pid in "${CHILDREN[@]}"; do
        if kill -0 "${pid}" 2>/dev/null; then
            kill -TERM "${pid}" 2>/dev/null || true
        fi
    done
    sleep 1
    for pid in "${CHILDREN[@]}"; do
        if kill -0 "${pid}" 2>/dev/null; then
            kill -KILL "${pid}" 2>/dev/null || true
        fi
    done
    echo "==> done"
}
trap cleanup EXIT INT TERM

echo "================================================================"
echo " 24h soak"
echo "----------------------------------------------------------------"
echo "  duration:    ${DURATION}"
echo "  target rps:  ${RPS}"
echo "  concurrency: ${CONCURRENCY}"
echo "  gateway:     ${GATEWAY}"
echo "  out:         ${OUT_DIR}"
echo "================================================================"

# 1. Mock upstream — closer-to-prod latency profile (200ms ± 80ms).
echo "==> starting mock upstream on :${MOCK_PORT}"
"${ROOT}/mockupstream" --listen ":${MOCK_PORT}" --base-ms 200 --jitter-ms 80 \
    > "${OUT_DIR}/mock.log" 2>&1 &
CHILDREN+=("$!")
sleep 2

# 2. Monitor — scrapes pprof every 60s for the entire duration.
echo "==> starting soak monitor"
"${ROOT}/soakmonitor" \
    --gateway "${GATEWAY}" \
    --interval 60s \
    --duration "${DURATION}" \
    --out "${OUT_DIR}/monitor" \
    > "${OUT_DIR}/monitor.log" 2>&1 &
CHILDREN+=("$!")
sleep 1

# 3. Harness — steady RPS for the full duration.
echo "==> starting load harness @ ${RPS} rps for ${DURATION}"
"${ROOT}/harness" \
    --target "${GATEWAY}/v1/chat/completions" \
    --model loadtest-mock \
    --rps "${RPS}" \
    --duration "${DURATION}" \
    --concurrency "${CONCURRENCY}" \
    --out "${OUT_DIR}/harness" \
    > "${OUT_DIR}/harness.log" 2>&1 &
CHILDREN+=("$!")

echo ""
echo "==> All processes started. Tailing monitor output..."
echo "    (Ctrl-C kills the whole soak cleanly.)"
echo ""

# Tail the monitor so the operator sees live progress without needing
# multiple terminals.
tail -f "${OUT_DIR}/monitor.log"
