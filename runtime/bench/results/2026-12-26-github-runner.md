# TideRT and LangGraph: the same agent, the same model

| | Run 1 | Runs 2 and 3 |
|---|---|---|
| CPU | Intel Xeon Platinum 8573C, 4 cores | AMD EPYC 7763, 4 cores |
| Memory | 16 GB | 16 GB |
| TideRT | v0.6.3-23-g67fdfe79 | v0.6.3-30-gb430f7f8 |

Go 1.27.5, Python 3.13.18, langgraph 1.3.3, langchain-openai 1.8.9, on Linux.

Runs 51898403972, 51912639378 and 51912645453 of the Bench workflow, `model` scenario only, 10,000 conversations of 3 turns per level.

Each turn is a model call that asks for a tool, one HTTP tool call, and a model call that answers, against the same mock model. Figures are the median of the 3 runs; errors are the total of the 3 runs. Memory and CPU are the runtime's own processes; the database server is not counted on either side.

## model

Each model call takes 1 s, like a real model: how many conversations the runtime carries at once.

### postgres

| Concurrent conversations | Turns/s TideRT | Turns/s LangGraph | × | p99 TideRT | p99 LangGraph | Peak memory TideRT | Peak memory LangGraph | CPU per turn TideRT | CPU per turn LangGraph | Errors TideRT | Errors LangGraph |
|---|---|---|---|---|---|---|---|---|---|---|---|
| 500 | 233 | 90 | 2.6 | 2794 ms | 7302 ms | 1546 MB | 729 MB | 7.74 ms | 35.28 ms | 0 | 0 |
| 1000 | 312 | 88 | 3.6 | 4652 ms | 14507 ms | 2626 MB | 771 MB | 7.47 ms | 36.05 ms | 0 | 0 |
| 2000 | 363 | 87 | 4.2 | 8350 ms | 32143 ms | 3780 MB | 885 MB | 6.76 ms | 36.21 ms | 0 | 0 |
| 5000 | 369 | 84 | 4.4 | 23560 ms | 92607 ms | 5071 MB | 1185 MB | 6.74 ms | 37.38 ms | 0 | 1240 |

### sqlite

| Concurrent conversations | Turns/s TideRT | Turns/s LangGraph | × | p99 TideRT | p99 LangGraph | Peak memory TideRT | Peak memory LangGraph | CPU per turn TideRT | CPU per turn LangGraph | Errors TideRT | Errors LangGraph |
|---|---|---|---|---|---|---|---|---|---|---|---|
| 500 | 235 | 47 | 5.0 | 2843 ms | 12185 ms | 1544 MB | 194 MB | 7.50 ms | 20.89 ms | 0 | 0 |
| 1000 | 323 | 46 | 7.1 | 4474 ms | 24488 ms | 2621 MB | 253 MB | 7.41 ms | 21.24 ms | 0 | 0 |
| 2000 | 375 | 44 | 8.5 | 8038 ms | 50272 ms | 3786 MB | 372 MB | 6.69 ms | 22.07 ms | 0 | 0 |
| 5000 | 386 | 30 | 13.0 | 20412 ms | 119917 ms | 5276 MB | 1078 MB | 6.56 ms | 32.99 ms | 0 | 29884 |

TideRT answered every turn of the three runs, 90,000 per level. A conversation that fails to open plays no further turn. The load generator keeps the first error of each level. For LangGraph at 5,000 conversations it was, in each run, a connection reset on Postgres, and on SQLite a turn with no answer within its 120 s limit. Turns per second and latency count the turns that were answered.

Shared runners, not a dedicated machine: take the ratios more than the absolute figures. TideRT holds more memory than LangGraph at every level.

Reproduce: `bench/suite.sh` (see bench/README.md). Raw results: `all.jsonl`.
