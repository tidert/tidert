#!/usr/bin/env bash
# Every version runs on this machine, in turn, twice. The gateway has cores 0-1;
# the fake model and the load generator have cores 2-3.
set -euo pipefail
sudo sysctl -qw net.ipv4.ip_local_port_range="1024 65000" net.core.somaxconn=65535 net.ipv4.tcp_tw_reuse=1
sudo prlimit --pid $$ --nofile=1000000:1000000
lscpu | grep 'Model name'
export TIDE_GATEWAY_ADMIN_KEY=$(openssl rand -hex 32) TIDE_GATEWAY_MASTER_KEY=$(openssl rand -hex 32) PGPASSWORD=postgres
stream=""; [ "$KIND" = streamed ] && stream="--stream"
taskset -c 2-3 /tmp/b/mock --listen 127.0.0.1:9001 --base-ms 200 --jitter-ms 0 >/tmp/mock.log 2>&1 &
up=http://127.0.0.1:9001/v1; gw=0; n=0
admin() { curl --fail-with-body -sS -X POST "http://127.0.0.1:8002$1" -H "Authorization: Bearer $TIDE_GATEWAY_ADMIN_KEY" -H 'Content-Type: application/json' -d "$2"; }
start() { # binary, then VAR=value
  bin=$1; shift; n=$((n+1)); psql -q -h 127.0.0.1 -U postgres -c "CREATE DATABASE g$n" >/dev/null
  env "$@" TIDE_GATEWAY_DATABASE_URL="postgres://postgres:postgres@127.0.0.1:5432/g$n?sslmode=disable" taskset -c 0-1 /tmp/b/$bin >/tmp/gateway.log 2>&1 & gw=$!
  for _ in $(seq 60); do curl -fsS -o /dev/null http://127.0.0.1:8002/healthz 2>/dev/null && break; sleep 0.5; done
  admin /admin/providers "{\"slug\":\"fake\",\"name\":\"Fake\",\"base_url\":\"$up\",\"compat\":\"openai_compat\",\"auth_type\":\"api_key\"}" >/dev/null
  cred=$(admin /admin/credentials '{"provider_slug":"fake","label":"m","raw_value":"sk-fake"}' | jq -r .id)
  admin /admin/models '{"alias":"m","provider_slug":"fake","real_model_id":"m","cost_per_1k_input_tokens":0.001,"cost_per_1k_output_tokens":0.002,"max_context_tokens":128000}' >/dev/null
  admin /admin/routes "{\"model_alias\":\"m\",\"credential_id\":\"$cred\",\"priority\":1,\"provider_slug\":\"fake\",\"real_model_id\":\"m\",\"compat\":\"openai_compat\",\"base_url\":\"$up\"}" >/dev/null
  key=$(admin /v1/api-keys '{"name":"load","scopes":["chat:write","models:read"]}' | jq -r .token)
}
stop() { kill $gw; wait $gw 2>/dev/null || true; }
load() { taskset -c 2-3 /tmp/b/harness $stream --target "$1" --auth "$key" --model m --rps "$2" --concurrency $(($2/2+200)) --duration "$3s" --out /tmp/r >/tmp/h.log 2>&1 || true; }
run() { # label url rps
  c0=$(awk '{print $14+$15}' /proc/$gw/stat); load "$2" "$3" 12; c1=$(awk '{print $14+$15}' /proc/$gw/stat)
  v() { grep "$1" /tmp/h.log | awk -v f="$2" '{print $f}'; }
  printf 'RESULT %-10s rps=%-5s ok=%s sent/s=%s p50=%s p99=%s p99.9=%s cpu=%s%% mem=%sMB\n' "$1" "$3" "$(grep 'OK:' /tmp/h.log | grep -oE '\(.*\)')" "$(v Throughput 2)" "$(v 'p50 lat' 3)" "$(v 'p99 lat' 3)" "$(v 'p99.9' 3)" $(((c1-c0)/12)) "$(awk '/VmRSS/{print int($2/1024)}' /proc/$gw/status)"
}
g=http://127.0.0.1:8002/v1/chat/completions
start new; load $g 1500 5
curl -sS -o /tmp/cpu.pb -H "Authorization: Bearer $TIDE_GATEWAY_ADMIN_KEY" 'http://127.0.0.1:8002/debug/pprof/profile?seconds=15' & c=$!
load $g 1500 18; wait $c; stop
go tool pprof -top -cum -nodecount=400 /tmp/b/new /tmp/cpu.pb 2>/dev/null | grep -E "tidert|bifrost|gcBgMark|mallocgc|json" | head -60 | sed 's/^/PROF /'
go build -pgo=/tmp/cpu.pb -o /tmp/b/pgo ./cmd/gateway
for round in 1 2; do
  for v in main new gc pgo; do
    case $v in gc) start new GOGC=400 GOMEMLIMIT=1GiB;; *) start $v GOGC=100;; esac
    load $g 500 3
    [ $v = main ] && run direct "$up/chat/completions" 3000
    for r in 1000 2000 3000; do run $v $g $r; done
    stop
  done
done
