# TideRT and LangGraph: the same agent, the same model

| | |
|---|---|
| CPU | INTEL(R) XEON(R) PLATINUM 8573C, 4 cores |
| Memory | 16 GB |
| OS | Linux 7.0.0-1024-azure |
| TideRT | v0.6.3-23-g67fdfe79 |
| Go | go1.27.5 |
| Python | 3.13.18 |
| LangGraph | langgraph==1.3.3, langchain-openai==1.8.9 |

Run 51898403972 of the Bench workflow, `model` scenario only, 10,000 conversations of 3 turns per level.

Each turn is a model call that asks for a tool, one HTTP tool call, and a model call that answers, against the same mock model. One run per level. Memory and CPU are the runtime's own processes; the database server is not counted on either side.

## model

Each model call takes 1 s, like a real model: how many conversations the runtime carries at once.

### postgres

| Concurrent conversations | Turns/s TideRT | Turns/s LangGraph | × | p99 TideRT | p99 LangGraph | Peak memory TideRT | Peak memory LangGraph | CPU per turn TideRT | CPU per turn LangGraph | Errors TideRT | Errors LangGraph |
|---|---|---|---|---|---|---|---|---|---|---|---|
| 500 | 225 | 99 | 2.3 | 3114 ms | 6884 ms | 1546 MB | 729 MB | 7.84 ms | 32.19 ms | 0 | 0 |
| 1000 | 301 | 97 | 3.1 | 4652 ms | 12940 ms | 2634 MB | 776 MB | 7.67 ms | 33.28 ms | 0 | 0 |
| 2000 | 356 | 96 | 3.7 | 7800 ms | 29235 ms | 3804 MB | 886 MB | 6.76 ms | 33.58 ms | 0 | 0 |
| 5000 | 356 | 93 | 3.8 | 23560 ms | 87408 ms | 5268 MB | 1179 MB | 6.79 ms | 34.73 ms | 0 | 623 |

### sqlite

| Concurrent conversations | Turns/s TideRT | Turns/s LangGraph | × | p99 TideRT | p99 LangGraph | Peak memory TideRT | Peak memory LangGraph | CPU per turn TideRT | CPU per turn LangGraph | Errors TideRT | Errors LangGraph |
|---|---|---|---|---|---|---|---|---|---|---|---|
| 500 | 221 | 46 | 4.8 | 3891 ms | 12329 ms | 1578 MB | 194 MB | 7.97 ms | 20.60 ms | 0 | 0 |
| 1000 | 312 | 46 | 6.8 | 4617 ms | 24131 ms | 2707 MB | 253 MB | 7.75 ms | 20.75 ms | 0 | 0 |
| 2000 | 371 | 45 | 8.3 | 7550 ms | 49152 ms | 3786 MB | 372 MB | 6.69 ms | 21.26 ms | 0 | 0 |
| 5000 | 386 | 33 | 11.7 | 20412 ms | 119917 ms | 5259 MB | 1078 MB | 6.56 ms | 28.65 ms | 0 | 5990 |

The load generator keeps the first error of each level. For LangGraph at 5,000 conversations it was a connection reset on Postgres, and on SQLite a turn with no answer within its 120 s limit. Turns per second and latency count the turns that were answered.

A shared runner, not a dedicated machine: take the ratios more than the absolute figures. TideRT holds more memory than LangGraph at every level.

Reproduce: `bench/suite.sh` (see bench/README.md). Raw results: `all.jsonl`.

