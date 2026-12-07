# Deploying gateway-go

Two supported deployment paths. Production is **Linux + systemd**;
Windows service is for local dev and small on-prem setups.

## Linux (production)

```bash
# 1. Build for the target host (set GOOS=linux if cross-compiling).
go build -o gateway-go ./cmd/gateway

# 2. Create the runtime user.
sudo useradd --system --no-create-home --shell /usr/sbin/nologin fluxrt

# 3. Lay out the install.
sudo install -d -o fluxrt -g fluxrt /opt/fluxrt-gateway
sudo install -d -o fluxrt -g fluxrt /var/log/fluxrt
sudo install -d -o root      -g fluxrt -m 0750 /etc/fluxrt
sudo install -m 0755 gateway-go /opt/fluxrt-gateway/

# 4. Drop in the env file (chmod 0640 so the runtime user can read
#    but nothing else can). Required keys:
#      FLUXRT_GATEWAY_ADDR=:443
#      FLUXRT_GATEWAY_DATABASE_URL=postgres://...
#      FLUXRT_GATEWAY_MASTER_KEY=<32-byte b64url>
#      FLUXRT_GATEWAY_AUTH_JWKS_URL=https://auth.example.com/.well-known/jwks.json
#      FLUXRT_GATEWAY_TLS_CERT_FILE=/etc/fluxrt/tls/fullchain.pem
#      FLUXRT_GATEWAY_TLS_KEY_FILE=/etc/fluxrt/tls/privkey.pem
#      FLUXRT_GATEWAY_PREAUTH_IP_RPS=30
#      FLUXRT_GATEWAY_PREAUTH_IP_BURST=60
#      FLUXRT_GATEWAY_TRUST_PROXY_HEADERS=0
#      FLUXRT_GATEWAY_GLOBAL_COST_CAP_USD=500
#      FLUXRT_GATEWAY_GLOBAL_COST_PERIOD=monthly
sudo install -m 0640 -o root -g fluxrt gateway.env /etc/fluxrt/

# 5. Apply the schema migration for the global cost ceiling.
psql "$DATABASE_URL" -f migrations/001_gateway_global_cost.sql

# 6. Install the systemd unit + enable on boot.
sudo install -m 0644 deploy/systemd/fluxrt-gateway.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now fluxrt-gateway

# 7. Verify.
sudo systemctl status fluxrt-gateway
journalctl -u fluxrt-gateway -f
curl -sk https://localhost/healthz
```

The unit restarts on crash (`Restart=on-failure`, 5s backoff, max 10
restarts/60s before giving up). For cert rotation (Let's Encrypt) a
`certbot --post-hook 'systemctl reload fluxrt-gateway'` triggers a
zero-downtime cert reload — actually, the Go HTTP server doesn't
support live cert reload out of the box, so use:

```bash
sudo systemctl restart fluxrt-gateway
```

The shutdown is graceful (`httpServer.Shutdown` with the configured
`SHUTDOWN_GRACE_S`).

## Windows (dev / on-prem)

```powershell
# Install the service wrapper (uses pywin32 under the hood).
fluxrt gateway-service install --binary "C:\path\to\gateway-go.exe"

# Start it.
sc start FluxRTGateway

# Configure auto-restart on failure (SCM recovery actions, equivalent
# to systemd's Restart=on-failure).
sc failure FluxRTGateway reset= 60 actions= restart/5000/restart/5000/restart/30000
```

The Windows service does NOT currently expose a flag to set the SCM
recovery actions automatically; run the `sc failure` command once
after install. Filed as a TODO.

## TLS

- If `FLUXRT_GATEWAY_TLS_CERT_FILE` AND `_KEY_FILE` are both set,
  the gateway calls `ListenAndServeTLS` — terminate TLS at the
  gateway directly.
- Otherwise it serves plain HTTP — put a TLS-terminating reverse
  proxy (Caddy, nginx, Cloudflare) in front and set
  `FLUXRT_GATEWAY_TRUST_PROXY_HEADERS=1` so the per-IP limiter
  honours `X-Forwarded-For`.

Never run plain HTTP on a public address with proxy headers trusted
unless you're 100% sure the proxy strips client-supplied XFF.

## Pre-auth IP limiter

Tuning:

- `FLUXRT_GATEWAY_PREAUTH_IP_RPS` — sustained rate per IP (default
  30).
- `FLUXRT_GATEWAY_PREAUTH_IP_BURST` — burst size (default 60).

Sized for legitimate browser bursts (multi-tab dashboards, retry
storms after a transient 5xx). Real users with shared NAT (corp,
mobile carriers) should fit under this; if they don't, raise it.

## Building for maximum performance

```bash
# Standard build.
go build -o gateway-go ./cmd/gateway

# With Profile-Guided Optimization (Go 1.21+, free +5-15 % throughput).
# See cmd/gateway/PGO.md for capturing default.pgo.
go build -pgo=auto -o gateway-go ./cmd/gateway

# Production: strip debug symbols + disable CGO for static binary.
CGO_ENABLED=0 go build -pgo=auto -trimpath -ldflags="-s -w" \
    -o gateway-go ./cmd/gateway
```

## Speculative race dispatch

For latency-critical chats, set the `X-Runtime-Race-Count` request
header to fire the same prompt at N providers in parallel and return
the FIRST response (cancelling the others). Cap is 4 to bound cost.

```bash
curl -X POST https://gateway/v1/chat/completions \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Runtime-Race-Count: 2" \
  -d '{"model":"claude-sonnet-4-6","messages":[...]}'
```

p95 latency typically drops to that of the second-fastest provider
(often a major win when one upstream has a transient slowdown). Costs
~2× tokens on the racers (only the WINNER is billed for completion;
the losers' partial work is wasted upstream-side). Use sparingly — on
high-volume endpoints the 2× ratio dwarfs the latency win.

## HTTP/2

Enabled automatically:

- HTTPS path: HTTP/2 via ALPN negotiation
- HTTP path: h2c (HTTP/2 cleartext) for reverse-proxied deployments

Tuned for high concurrency:
`MaxConcurrentStreams=1000`, `MaxReadFrameSize=1 MiB`. Clients that
only speak HTTP/1.1 still work — Go's wrapper handles both.

## Capacity tuning

Defaults are sized for a single instance handling **~5K req/s
sustained** and **~20K connections in flight**. The whole hot path is
lock-free; nothing in the gateway serialises beyond per-bucket atomic
rate limiters. Real ceiling per instance is the upstream LLM provider
quota, not the gateway.

### Reference numbers (all overridable via env)

| Setting | Env | Default | When to raise |
|---|---|---|---|
| sync.Pool init (no concurrency cap) | `FLUXRT_GATEWAY_BIFROST_POOL_SIZE` | 5000 | >5K req/s sustained: 10000 to cut GC pressure |
| Per-user RPS / burst | `FLUXRT_GATEWAY_USER_RPS` / `_BURST` | 5000 / 10000 | Shared dashboards behind one user |
| Per-IP RPS / burst (pre-auth) | `FLUXRT_GATEWAY_PREAUTH_IP_RPS` / `_BURST` | 200 / 400 | Large NAT (mobile carrier) → 1000 / 2000 |
| DB pool max conns | `FLUXRT_GATEWAY_DB_MAX_CONNS` | 200 | >10K req/s: 800 + PgBouncer |
| Read / Write / Idle timeout | `FLUXRT_GATEWAY_READ_S` / `_WRITE_S` / `_IDLE_S` | 60 / 600 / 300 | Long streaming responses: raise WRITE_S |
| Max request body | `FLUXRT_GATEWAY_MAX_REQUEST_BYTES` | 4 MB | Large image-in-prompt: 10 MB |
| systemd FD limit | unit `LimitNOFILE` | 1 048 576 | almost never |
| systemd proc limit | unit `LimitNPROC` | 65 536 | almost never |

### When you need >5K req/s on one instance

1. Bump `BIFROST_POOL_SIZE` to 10 000+
2. Bump `DB_MAX_CONNS` to 400-800 (and verify Postgres `max_connections`)
3. Put PgBouncer between gateway and Postgres if you stack instances
4. Check Linux `sysctl net.core.somaxconn` (default 4096 — raise to 65535)
5. Check `net.ipv4.tcp_max_syn_backlog` (default 1024 — raise to 8192)

### Scaling beyond ~10K req/s

The hot path is lock-free so vertical scaling stays linear. But the
upstream LLM providers (OpenAI, Anthropic, etc.) will rate-limit your
keys long before the gateway itself starts struggling. Past
~10K req/s the right move is:

- **Horizontal**: N instances behind a TCP/HTTP LB. Cluster-sync via
  Postgres LISTEN/NOTIFY already keeps cache + quota state coherent.
- **Multiple upstream credentials per provider**: declare extra rows
  in `gateway_credentials` + `gateway_routes`. Failover walks them in
  priority order automatically.
- **PgBouncer** in `transaction` pool mode in front of Postgres so 50
  gateway instances × 200 conns = 10 000 logical conns map onto a
  few hundred physical ones.

## Global cost ceiling

- `FLUXRT_GATEWAY_GLOBAL_COST_CAP_USD` — org-wide cap (default 0 =
  disabled).
- `FLUXRT_GATEWAY_GLOBAL_COST_PERIOD` — `daily` or `monthly`
  (default `monthly`).

When the running total reaches the cap, every new chat completion
returns HTTP 402 with `{"detail": {"code": "global_cap_reached", ...}}`
until the next period rollover. The in-memory counter is the source
of truth within a single instance; the `gateway_global_cost` table
persists it across restarts and aggregates across instances (one row
per successful completion).
