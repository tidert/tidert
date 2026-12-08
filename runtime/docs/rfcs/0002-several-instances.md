# RFC 0002: Running several instances of the runtime

Status: draft (2026-12-08). Implementation: five changes, each usable on its own (section 9).

## 1. Summary

A deployment runs one `fluxrtd` today. Its sessions are written to its own disk, and much of what it knows lives
in its memory. This RFC lets several instances serve one deployment behind a plain load balancer:

- each session has one **owner** instance at a time, recorded in the database with a lease;
- an instance that receives a request for a session it does not own forwards it to the owner;
- the session log moves behind an interface, with a Postgres backend for multi-instance deployments;
- the caches learn about writes made by other instances.

A single instance with SQLite and local files keeps working exactly as it does now. Nothing in this RFC adds a
database read to a turn.

## 2. Motivation

In production, the runtime serving two hosted products runs as one container with one volume. It cannot be
scaled out, and a restart interrupts every running turn. The project's stated target is millions of sessions,
with idle ones costing almost nothing. That needs more than one process.

Starting a second instance on the same database today would be unsafe, not just slow:

- both instances could run a turn of the same session at once, each appending to its own copy of the log;
- a cached value written by one instance would never refresh on the other (section 3, row 2);
- an approval answered on the instance that did not ask for it finds no waiter;
- a token signed by one instance would be rejected by the other if each generated its own key.

## 3. What is per-process today

| # | State | Where | Effect with two instances |
|---|---|---|---|
| 1 | Session log, snapshots, blobs | `internal/application/sessionstore` (one `events.jsonl` per session under `sessions.root`) | Each instance sees only the sessions it wrote |
| 2 | Cache freshness | `internal/infrastructure/persistence/db/versions.go`: table versions are counters bumped by this process's own writes | Caches never see the other instance's writes |
| 3 | Live sessions, one turn at a time per session | `sessionstore.Bus`, `internal/transport/server/session_queue.go` | Two turns of one session can run at once |
| 4 | Stream subscribers | `Bus.Subscribe` | A client connected to instance B sees nothing produced on A |
| 5 | Pending approvals and questions | `internal/application/policy/approval` (`Registry`), ask-user registry | The answer reaches an instance with no waiter |
| 6 | Installed apps | `apps.root` on local disk | An app installed through A does not exist on B |
| 7 | Token signing keys | `loadOrCreateSigningKey`: created on first start if the file is missing | Each instance signs with its own key |
| 8 | Timed work | Tickers in `internal/transport/server`; only `kb-recrawl`, `signin-prune` and `agent-msg-gc` take the `sweep_leases` lease | Unleased work that touches shared data runs twice |
| 9 | Concurrency caps, HTTP rate limits | `runtime.max_concurrent_turns_*`, `httplimit` | Limits apply per instance |

Two pieces already help:

- **`sweep_leases`** (`internal/transport/server/sweep_lease.go`) runs a named job on one instance at a time.
- **Streams resume from a sequence number** (`since` on the events endpoints). A client that reconnects elsewhere
  loses nothing.

## 4. Goals and non-goals

Goals:

- Any number of identical instances behind a load balancer with no session affinity.
- Losing an instance loses no committed event. Its sessions continue on another instance within one lease period.
- The turn's hot path stays free of database reads, as `ARCHITECTURE.md` requires.
- One instance on SQLite and local files behaves as today, with no new dependency.

Non-goals:

- Moving one running turn between instances. A turn interrupted by a crash ends as interrupted, as it does today
  after a restart.
- Multi-region deployments and cross-region latency.
- Sharing the per-process worker pools (LLM, MCP, tokenizer): each instance keeps its own.

## 5. Session ownership

A new table records who runs each session:

```sql
CREATE TABLE session_owners (
  session_id  text PRIMARY KEY,
  instance_id text        NOT NULL,
  epoch       bigint      NOT NULL,
  until       timestamptz NOT NULL
);
```

- **Claim.** An instance that needs a session it does not hold claims it in one statement. The statement succeeds
  only if no other instance holds an unexpired lease, and it increments `epoch` on every change of owner.
- **Renewal.** It is batched: one `UPDATE … WHERE instance_id = $me` per renewal period covers every session the
  instance holds. The cost does not grow with the number of sessions.
- **Release.** A session idle long enough to be evicted from memory (the existing idle eviction) is released. So
  is every session of an instance that shuts down cleanly, after `server.turn_drain_timeout`.
- **Fencing.** Every append carries the writer's epoch (section 6). A previous owner that lost its lease, for
  example after a long GC pause, cannot write after the new owner has taken over.

Lease length: 15 s, renewed every 5 s. These are settings; the values are a starting point to measure, not a
promise.

### Instance registry and forwarding

```sql
CREATE TABLE runtime_instances (
  instance_id text PRIMARY KEY,
  address     text        NOT NULL,  -- private host:port, never exposed to clients
  seen_at     timestamptz NOT NULL
);
```

1. A request that names a session (message, stream, approval, cancel) is checked against the in-memory ownership
   cache. If the instance owns the session, nothing changes.
2. Otherwise the instance reads `session_owners`. If the owner's lease is valid, it proxies the request to the
   owner's private address, streams included, and keeps the answer.
3. If no valid lease exists, it claims the session and serves the request itself.

Forwarding is internal: clients and load balancers need no stickiness. Instances authenticate each other with a
shared secret (`server.cluster_secret`), and forwarded requests are accepted only on the private listener.

Two alternatives were rejected:

- **Sticky routing at the load balancer** (hash on session id) leaves the hard parts unsolved: what happens when an
  instance leaves, and the requests that do not carry a session id. Most hosted platforms cannot hash on a path or
  a header either.
- **Answering 307 with the owner's address** would expose internal addresses, and it fails for streams behind
  proxies.

## 6. The session log

`sessionstore` writes through sharded flushers to JSONL files. This RFC puts the durable part behind an interface
and keeps the in-memory projection, the bus and the snapshots' format as they are:

```go
type Log interface {
    Append(ctx context.Context, sid string, epoch uint64, events []Event) error // batched by the shard flushers
    Read(ctx context.Context, sid string, fromSeq uint64) (EventIterator, error)
    PutSnapshot(ctx context.Context, sid string, seq uint64, data []byte) error
    Snapshot(ctx context.Context, sid string) (seq uint64, data []byte, err error)
}
```

- **`files`** is today's code, unchanged, and remains the default.
- **`postgres`** stores events in `session_events(session_id, seq, epoch, body jsonb)`, with primary key
  `(session_id, seq)`. That key gives idempotent retries for free. An append is one batched `INSERT` in a
  transaction that first checks that `session_owners.epoch` still matches. Snapshots go to `session_snapshots`.
- **Large blobs** (attachments, generated media) stay out of Postgres. They go to an object store behind a small
  `BlobStore` interface, with local-disk and S3-compatible implementations.

The flushers already batch writes (`sessions.batch_max`, `sessions.flush_interval`), so the Postgres backend
inherits the same number of round trips per batch, not per event. Before this backend is the default for
multi-instance deployments, `scripts/bench-gate.sh` gets an append-throughput case for each backend.

Existing file-backed sessions move with a one-time command (`fluxrt sessions import`). It reads each session
directory and writes its events and latest snapshot.

## 7. Cache freshness across instances

Today `db.TableVersion(table)` changes only when this process writes. The caches that the hot path reads compare
versions to decide whether to reload. The change keeps that contract and adds a source of bumps:

- after a commit that wrote table `t`, the writer sends `NOTIFY fluxrt_tables, 't'`;
- each instance keeps one `LISTEN fluxrt_tables` connection and bumps its local counter for `t` on each
  notification;
- while that connection is down, and once when it comes back, the instance bumps every table. A missed
  notification costs a reload, never a stale read.

On SQLite nothing changes: there is one process.

`LISTEN` needs a session-mode connection. Deployments behind a pooler in transaction mode (PgBouncer) must give
the listener a direct connection: `database.listen_dsn`, which defaults to `database.dsn`.

## 8. The other per-process state

| # | State | Change |
|---|---|---|
| 3 | One turn at a time per session | Unchanged: only the owner runs turns. Section 5 makes this hold across instances |
| 4 | Stream subscribers | Forwarded to the owner. When ownership moves, the stream ends with a `moved` control event and the client resumes with `since`, which it already supports |
| 5 | Approvals and questions | Answers are forwarded to the owner, where the waiter is. If the owner died, the new owner resumes through `resumeOrphanApproval`, which now finds the session's log |
| 6 | Installed apps | The bundle is stored once (Postgres for the manifest and small files, `BlobStore` for the rest), keyed by content hash. Each instance materialises it under `apps.root` as a cache |
| 7 | Signing keys | In multi-instance mode the keys come from configuration (a file or a secret mounted on every instance). An instance refuses to start if it would generate one. JWKS publishes the current and the previous key, for rotation |
| 8 | Timed work | Every ticker in `internal/transport/server` is classified as local (memory release, watchdog, heartbeats) or shared. Every shared one goes through `leads`. A test fails when a new ticker is added without a classification |
| 9 | Caps and rate limits | They stay per instance and protect that process. The docs say so; deployments that need a global HTTP limit set it at the load balancer |

Multi-instance mode is explicit: `server.instances: multi` requires Postgres, the `postgres` session log,
configured signing keys and a cluster secret. It refuses to start without them. The default, `single`, is today's
behaviour.

## 9. Implementation plan

Each step ships on its own, keeps single-instance deployments unchanged, and comes with its tests.

1. **Session log interface.** `Log` and `BlobStore`, the `files` implementations (today's code moved behind them),
   then the `postgres` log and `fluxrt sessions import`. Tests: today's sessionstore suite runs against both
   backends; a crash-recovery test runs on Postgres.
2. **Cache freshness.** `NOTIFY`/`LISTEN` on table versions. Test: two daemons on one Postgres; a write on one
   refreshes a cache on the other within one notification, and in full after a dropped listener.
3. **Ownership and forwarding.** `session_owners`, `runtime_instances`, the claim and renewal, fencing, and
   forwarding of requests and streams. Tests: two instances; a conversation alternates between them on every
   message; a stale owner's append is refused.
4. **Shared configuration.** App bundles, signing keys from configuration, the ticker classification and its test,
   and the `server.instances` setting with its start-up checks.
5. **Multi-instance CI.** A CI job starts two runtimes and a proxy that alternates between them on one Postgres.
   It runs `examples/connect-your-product/e2e.sh` through the proxy, then kills the owner of a conversation in the
   middle and checks that the next message is answered on the other instance.

Steps 1 and 2 are independent and can be built in parallel. Step 3 needs step 1.

## 10. Open questions

- **Should Postgres also hold blobs when no object store is configured?** That is simpler to run, but it grows the
  database quickly. The proposal: no. Multi-instance mode requires a `BlobStore`, and the local-disk one is
  refused there.
- **The lease length** trades failover time against renewal traffic. 15 s is a guess, to be measured in step 5.
- **Placing new sessions.** They are placed on the instance that receives them, which the load balancer spreads.
  A session started by a long-running channel (WhatsApp, Telegram) stays with that channel's poller. Whether that
  needs rebalancing is left for after step 5 measures it.
