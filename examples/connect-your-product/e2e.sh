#!/usr/bin/env bash
# Runs this example end to end, as its README does, with a mock model in place
# of a real one: the shop, the runtime, a customer's question, the shop's tool
# called with that customer's token. Run from the root of the repository after
# `make build`. CI runs it on every push.
set -euo pipefail

here=examples/connect-your-product
work=$(mktemp -d)

export SHOP_CLIENT_SECRET=$(openssl rand -hex 32)
export SHOP_CLIENT_SECRET_SHA256=$(printf %s "$SHOP_CLIENT_SECRET" | sha256sum | cut -d' ' -f1)
# The shop runs on this machine; with auth on, the runtime refuses local
# addresses unless the egress guard is off (see README).
export FLUXRT_EGRESS_GUARD=0
export MODEL=mock MODEL_API_KEY=mock MODEL_BASE_URL=http://127.0.0.1:9101/v1

wait_for() {
  for _ in $(seq 1 90); do curl -fsS -o /dev/null "$1" && return 0; sleep 1; done
  echo "$1 does not answer"; return 1
}

show_logs() {
  for f in "$work"/*.log "$work"/*.events; do [ -f "$f" ] && { echo "== $f"; tail -n 80 "$f"; }; done
  echo "== MCP lines of the runtime"; grep -iE 'mcp|tool|capab|inject|discover' "$work/runtime.log" | grep -v 'path=/health' | head -n 150 || true
}
trap 'status=$?; [ $status -ne 0 ] && show_logs; kill $(jobs -p) 2>/dev/null || true; rm -rf "$work" "$here/.data"; exit $status' EXIT

# Built first and run directly, so stopping the script stops them too.
go build -o "$work/mockllm" ./bench/mockllm
go build -o "$work/shop" ./$here/shop
"$work/mockllm" -v -tool list_orders -args '{}' >"$work/model.log" 2>&1 &
"$work/shop" >"$work/shop.log" 2>&1 &
wait_for http://127.0.0.1:9101/v1/models
wait_for http://127.0.0.1:3000/.well-known/jwks.json
FLUXRT_LOGGING__LEVEL=${E2E_LOG_LEVEL:-info} ./bin/fluxrtd -config $here/runtime.yaml run >"$work/runtime.log" 2>&1 &
wait_for http://127.0.0.1:8000/health

# ask <customer>: signs in, asks about their orders, prints the turn's events.
ask() {
  local jar="$work/$1.cookies" conversation
  curl -fsS -c "$jar" -o /dev/null -d "customer=$1" http://127.0.0.1:3000/signin
  conversation=$(curl -fsS -b "$jar" -H 'Content-Type: application/json' \
    -d '{"Message":"What did I order?"}' http://127.0.0.1:3000/api/send | jq -r .conversation)
  [ -n "$conversation" ] && [ "$conversation" != null ] || { echo "no conversation for $1"; return 1; }
  curl -fsS -N --max-time 120 -b "$jar" \
    "http://127.0.0.1:3000/api/events?conversation=$conversation&until=settled" >"$work/$1.events"
  cat "$work/$1.events"
}

expect() { grep -q -- "$2" "$work/$1.events" || { echo "FAIL: $1's events lack $2"; exit 1; }; }
refuse() { if grep -q -- "$2" "$work/$1.events"; then echo "FAIL: $1's events show $2"; exit 1; fi; }

ask alice >/dev/null
expect alice list_orders
expect alice 'Canvas tote'
expect alice turn.ended
refuse alice 'Wool scarf'

ask bob >/dev/null
expect bob list_orders
expect bob 'Wool scarf'
refuse bob 'Canvas tote'

echo "connect-your-product: Alice and Bob each got their own orders through the shop's tool"
