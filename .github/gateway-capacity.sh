#!/usr/bin/env bash
# The fake model, the gateway, its database and the load generator share this machine.
set -euo pipefail
sudo sysctl -qw net.ipv4.ip_local_port_range="1024 65000" net.core.somaxconn=65535 net.ipv4.tcp_max_syn_backlog=65535 net.ipv4.tcp_tw_reuse=1
sudo prlimit --pid $$ --nofile=1000000:1000000
nproc; free -g | sed -n 2p
export TIDE_GATEWAY_ADMIN_KEY=$(openssl rand -hex 32) TIDE_GATEWAY_MASTER_KEY=$(openssl rand -hex 32)
base=200; [ "$KIND" = inflight ] && base=10000
/tmp/b/mock --listen 127.0.0.1:9001 --base-ms $base --jitter-ms 0 >/tmp/mock.log 2>&1 &
/tmp/b/gateway >/tmp/gateway.log 2>&1 & gw=$!
trap 'tail -n 30 /tmp/gateway.log | cut -c1-400' EXIT
for _ in $(seq 60); do curl -fsS -o /dev/null http://127.0.0.1:8002/healthz 2>/dev/null && break; sleep 1; done
sleep 3; echo "RESULT memory at rest, no provider: $(awk '/VmRSS/{print int($2/1024)}' /proc/$gw/status) MB"
admin() { curl --fail-with-body -sS -X POST "http://127.0.0.1:8002$1" -H "Authorization: Bearer $TIDE_GATEWAY_ADMIN_KEY" -H 'Content-Type: application/json' -d "$2"; }
up=http://127.0.0.1:9001/v1
admin /admin/providers "{\"slug\":\"fake\",\"name\":\"Fake\",\"base_url\":\"$up\",\"compat\":\"openai_compat\",\"auth_type\":\"api_key\"}" >/dev/null
cred=$(admin /admin/credentials '{"provider_slug":"fake","label":"m","raw_value":"sk-fake"}' | jq -r .id)
admin /admin/models '{"alias":"m","provider_slug":"fake","real_model_id":"m","cost_per_1k_input_tokens":0.001,"cost_per_1k_output_tokens":0.002,"max_context_tokens":128000}' >/dev/null
admin /admin/routes "{\"model_alias\":\"m\",\"credential_id\":\"$cred\",\"priority\":1,\"provider_slug\":\"fake\",\"real_model_id\":\"m\",\"compat\":\"openai_compat\",\"base_url\":\"$up\"}" >/dev/null
answer=$(admin /v1/api-keys '{"name":"load","scopes":["chat:write","models:read"]}')
key=$(jq -r '.key // .token // .secret // .api_key // empty' <<<"$answer")
[ -n "$key" ] || { echo "no key; fields: $(jq -c 'keys' <<<"$answer")"; exit 1; }
curl -sS -o /tmp/one.json -w 'first call %{http_code} in %{time_total}s\n' http://127.0.0.1:8002/v1/chat/completions -H "Authorization: Bearer $key" -H 'Content-Type: application/json' -d '{"model":"m","messages":[{"role":"user","content":"hi"}]}'
echo "RESULT memory at rest, one provider used: $(awk '/VmRSS/{print int($2/1024)}' /proc/$gw/status) MB"
run() { # label url rps workers seconds
  c0=$(awk '{print $14+$15}' /proc/$gw/stat)
  /tmp/b/harness --target "$2" --auth "$key" --model m --rps "$3" --concurrency "$4" --duration "$5s" --out /tmp/r >/tmp/h.log 2>&1 &
  h=$!; peak=0
  while kill -0 $h 2>/dev/null; do
    n=$(ss -Htn state established '( sport = :9001 )' | wc -l); [ "$n" -gt "$peak" ] && peak=$n; sleep 2
  done
  wait $h || true
  c1=$(awk '{print $14+$15}' /proc/$gw/stat)
  echo "RESULT $1 rps=$3 workers=$4 | $(grep -E 'OK:|Throughput|p50 lat|p99 lat|p99.9' /tmp/h.log | sed 's/  */ /g' | tr '\n' ' ')| connections to the model=$peak gateway cpu=$(( (c1-c0) / $5 ))% of a core, memory=$(awk '/VmRSS/{print int($2/1024)}' /proc/$gw/status) MB | $(sed -n '/breakdown/,/^$/p' /tmp/h.log | tail -n +2 | tr -s ' ' | tr '\n' ';')"
}
if [ "$KIND" = latency ]; then
  for rps in 100 1000 2000 3000 4000; do
    run direct "$up/chat/completions" $rps $((rps/2+100)) 25
    run gateway http://127.0.0.1:8002/v1/chat/completions $rps $((rps/2+100)) 25
  done
  curl -sS -o /tmp/cpu.pb -H "Authorization: Bearer $TIDE_GATEWAY_ADMIN_KEY" 'http://127.0.0.1:8002/debug/pprof/profile?seconds=15' & c=$!
  run profiled http://127.0.0.1:8002/v1/chat/completions 2000 1100 20; wait $c
  go tool pprof -top -nodecount=25 /tmp/b/gateway /tmp/cpu.pb 2>/dev/null | sed 's/^/PROF flat /'
  go tool pprof -top -cum -nodecount=45 /tmp/b/gateway /tmp/cpu.pb 2>/dev/null | sed 's/^/PROF cum /'
else
  for n in 1000 5000 9000; do run gateway http://127.0.0.1:8002/v1/chat/completions $((n/10)) $n 45; done
fi
