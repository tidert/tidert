#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=${WORK:-$(mktemp -d -t tide-parallel-XXXX)}
AGENTS=${AGENTS:-"100 1000 5000 10000"}
CORES=${CORES:-"1 4 8 16"}
STEPS=${STEPS:-4}
WAIT_MS=${WAIT_MS:-250}
CPU_MS=${CPU_MS:-"0 1.25"}
ONLY=${ONLY:-}
RESULTS="$WORK/results.jsonl"
: >"$RESULTS"

echo "== building the TideRT side"
(cd "$ROOT" && go build -o "$WORK/tide-parallel" ./bench/parallel/tide)

if [ "$ONLY" != "tide" ]; then
  echo "== installing the LangGraph side in $WORK/venv"
  if [ ! -x "$WORK/venv/bin/python" ]; then
    python3 -m venv "$WORK/venv"
    "$WORK/venv/bin/pip" install -q -r "$ROOT/bench/langgraph/requirements.txt"
  fi
fi

for cpu in $CPU_MS; do
  for n in $AGENTS; do
    if [ "$ONLY" != "langgraph" ]; then
      "$WORK/tide-parallel" -agents "$n" -steps "$STEPS" -wait "${WAIT_MS}ms" -cpu "$(awk -v c="$cpu" 'BEGIN{printf "%dus", c*1000}')" | tee -a "$RESULTS"
    fi
    if [ "$ONLY" != "tide" ]; then
      "$WORK/venv/bin/python" -I "$ROOT/bench/parallel/langgraph/fanout.py" --agents "$n" --steps "$STEPS" --wait-ms "$WAIT_MS" --cpu-ms "$cpu" | tee -a "$RESULTS"
    fi
  done
done

if [ "$ONLY" != "langgraph" ]; then
  n=$(echo "$AGENTS" | awk '{print $NF}')
  for c in $CORES; do
    "$WORK/tide-parallel" -agents "$n" -steps "$STEPS" -wait "${WAIT_MS}ms" -cpu 1250us -cores "$c" | jq -c '. + {scaling: true}' | tee -a "$RESULTS"
  done
fi

echo
echo "agents  cpu/step  runtime                cores  wall      per agent   durable"
jq -r 'select(.scaling != true) | [.agents, .cpu_ms, .runtime, .cores, .wall_s, .rss_per_agent_kb, .durable] | @tsv' "$RESULTS" |
  awk -F'\t' '{printf "%-7s %-9s %-22s %-6s %-9s %-11s %s\n", $1, $2" ms", $3, $4, $5" s", sprintf("%.1f KB", $6), $7}'
echo
echo "TideRT, $(echo "$AGENTS" | awk '{print $NF}') agents with 1.25 ms of CPU per step, by cores:"
jq -r 'select(.scaling == true) | "  \(.cores) cores: \(.wall_s) s"' "$RESULTS"
echo
echo "results: $RESULTS"
