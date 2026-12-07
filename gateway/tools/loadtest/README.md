# gateway-go load test harness

End-to-end load tester for the gateway. Drives realistic HTTP traffic
at a target RPS, measures p50/p95/p99 latency, and optionally captures
pprof during the run so you can correlate hot spots with the load curve.

## What it tests

Routes you exercise:

- middleware chain (IP limit → auth → user limit → global cost cap → quota)
- routing picker (latency-aware, multi-route)
- credential + model + routes caches (sync.Map, lock-free)
- Bifrost dispatch
- response adapter pool (bifrostToLiteLLM)
- JSON encoding

What it does NOT test:

- real provider rate limits (mock returns instantly, ignores `Authorization`)
- TLS / HTTP/2 negotiation (use `--target https://…` against a TLS deploy)
- Postgres under cache miss storm (warm the cache before measuring)

## Components

- `cmd/mockupstream` — fake OpenAI-compatible server with configurable
  latency + failure injection. Replace your provider's `base_url` with
  `http://127.0.0.1:9001` to keep the test free.
- `cmd/harness` — the load generator. Open-loop scheduler holds the
  target RPS even when responses are slow.
- `sql/setup_mock_route.sql` — inserts `loadtest-mock` model + route
  pointing at the mock upstream.

## Quick start (60 s validation run)

```bash
# 1. Build
go build -o mockupstream.exe ./tools/loadtest/cmd/mockupstream
go build -o harness.exe      ./tools/loadtest/cmd/harness

# 2. Start mock upstream (separate terminal)
./mockupstream.exe --listen :9001 --base-ms 150 --jitter-ms 50

# 3. Wire the gateway to it
psql "$DATABASE_URL" -f tools/loadtest/sql/setup_mock_route.sql
# Force refresh: POST /admin/diag/refresh-cache (or restart gateway)

# 4. Run a small load test
./harness.exe \
    --target http://127.0.0.1:8002/v1/chat/completions \
    --model loadtest-mock \
    --rps 500 --duration 60s --concurrency 200
```

Output is printed every 2 s and a final report JSON saved under
`./loadtest-results/report-<ts>.json`.

## Sustained 1 h test (phase 2 of the prod-grade plan)

```bash
# Restart gateway with pprof endpoints exposed.
FLUXRT_GATEWAY_PPROF=1 ./gateway-go &

# Mock upstream tuned to mimic real provider latency.
./mockupstream.exe --listen :9001 --base-ms 200 --jitter-ms 80 \
                   --error-rate 0.01 &

# Harness: 5K RPS for 1 hour, scrape pprof every 5 min.
./harness.exe \
    --target http://127.0.0.1:8002/v1/chat/completions \
    --model loadtest-mock \
    --rps 5000 --duration 1h --concurrency 1000 \
    --pprof http://127.0.0.1:8002 --pprof-every 5m \
    --out ./loadtest-results/run-$(date +%s)
```

Final report tells you:

- can the gateway actually sustain 5K req/s?
- where's the tail at p95 / p99?
- what's the error breakdown (429? timeout? upstream 500?)
- pprof captures show what's CPU-bound at each phase

## Soak 24 h test (phase 3)

Two processes run in parallel: the harness keeps load steady, the
soak monitor scrapes the gateway's pprof endpoints and writes a CSV
with the trend.

```bash
# Terminal 1: monitor — scrapes every 60 s, runs until ctrl-c or
# --duration. Final report includes a linear-regression growth check
# on heap, stack, and goroutine count.
./soakmonitor.exe \
    --gateway http://127.0.0.1:8002 \
    --interval 60s \
    --duration 24h \
    --out ./loadtest-results/soak-$(date +%s)

# Terminal 2: load. 1000 rps is well within the gateway's hot path
# (no IP limiter throttling, no upstream saturation if your mock is
# tuned to ~200 ms). 24h × 1000 rps = ~86M req total.
./harness.exe \
    --target http://127.0.0.1:8002/v1/chat/completions \
    --model loadtest-mock \
    --rps 1000 --duration 24h --concurrency 500 \
    --out ./loadtest-results/soak-$(date +%s)
```

### What to watch in the monitor stdout

Each scrape line:

```
[ 1800s] heap_inuse=  45.3MB stack= 12.8MB goroutines=  517 threads= 22 gc=412 (1.2s total pause)
```

- `heap_inuse` — bytes Go runtime is actively using (excludes free
  spans). Should oscillate around a steady-state working set, not
  grow linearly. A growing heap = memory leak somewhere.
- `goroutines` — should track active load + a baseline. At idle the
  baseline is ~50-100 (background tasks: route prober, quota
  flusher, cluster sync listener, ...). Under 1000 rps with 50 ms
  upstream, expect baseline + ~50 in-flight = ~150. A growing
  goroutine count = goroutine leak.
- `stack` — total stack memory across all goroutines. Tracks
  goroutine count plus per-goroutine state. Growing stack with
  flat goroutine count = goroutines holding more deferred state
  per request (leak inside a single goroutine's call tree).
- `gc count` + `pause total` — GC churn. Pause total / gc count =
  avg pause per GC. Healthy: < 1 ms avg. Bad: pauses growing > 10 ms.

### Verdict at exit

The monitor runs a linear regression on each metric. Output is one
of:

```
✓ heap is stable                        (slope < 1 MB/min OR R² < 0.6)
⚠ heap appears to grow at +X MB/min     (slope > 1 MB/min AND R² > 0.6)
```

Run for ≥ 1 h before trusting the slope — short windows produce
noisy R² values.

### Companion checks (manual)

- DB connections via Postgres `pg_stat_activity`:

  ```sql
  SELECT count(*), state FROM pg_stat_activity
  WHERE application_name LIKE 'gateway-go%'
  GROUP BY state;
  ```

  Should hold steady at `MaxConns` ± a few. Growing `idle in
  transaction` count = connection leak in the gateway code.

- Gateway log for ERROR / fatal lines:

  ```bash
  grep -E 'ERROR|fatal' loadtest-results/gateway-*.log | tail -20
  ```

  Healthy soak = a few transient warns max, no fatals.

## Race header (test speculative dispatch)

Add `--race 2` to fire each request at 2 routes in parallel and keep
the first response:

```bash
./harness.exe --model loadtest-mock --rps 200 --duration 60s --race 2
```

Compare p95 with `--race 0` vs `--race 2` — typically a 30-50 % drop
on tail latency at the cost of 2× upstream calls.

## Chaos: failover under provider failure

Restart mock with `--error-rate 0.3` (30 % of responses return 500)
and watch:

- gateway's failover trail in usage events
- routehealth marks routes blocked after 3 consec fails
- harness sees errors briefly, then recovery as healthy routes take over

If you add a SECOND mock upstream + route at priority 1, the failover
into the priority-1 tier is visible in the trail.

## Multi-instance test (phase 5)

A `docker-compose.yml` lives in `tools/loadtest/multinode/` that spins
up:

- 3 gateway-go containers on :8002 / :8003 / :8004
- nginx LB on :8080 with round-robin
- shared Postgres on :5432

Run `docker compose -f tools/loadtest/multinode/docker-compose.yml up`
then point the harness at `:8080`. Validate that:

- LISTEN/NOTIFY propagates a cache invalidation in <100 ms across all
  three instances (insert a row in `gateway_models` and watch the
  cache miss timing on each)
- per-instance load is balanced (request log lines roughly even)
- a docker stop on one instance does NOT cause a chat outage
