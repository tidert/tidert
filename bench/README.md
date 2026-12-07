# Benchmark: FluxRT and LangGraph, same agent, same model

Don't take our numbers for it: run them.

```bash
bench/run.sh
```

## What is measured

The same shop-assistant agent runs on both runtimes. Each turn is one user message answered by the agent:

1. a model call that asks for a tool,
2. one HTTP tool call,
3. a model call that writes the answer.

The model is `bench/mockllm`, a deterministic OpenAI-compatible server on the same machine. It answers at once by default, so the figures are the cost of the runtime itself: API, agent loop, tool dispatch, persistence. Set `LATENCY=500ms` to add the time a real model takes.

| | FluxRT | LangGraph |
|---|---|---|
| Agent | `bench/fluxrt/bench-agent/app.yaml` | `bench/langgraph/server.py`, `create_react_agent` |
| Served by | `fluxrtd`, public API `/v1/conversations` with `wait` | FastAPI and uvicorn, one process |
| Conversation state | sessions on disk, SQLite | `AsyncSqliteSaver` checkpointer |
| Tool | `http.get` | an `httpx` tool |

`bench/load` opens conversations at a fixed concurrency and sends `TURNS` messages in each. It reports turns per second, p50, p95 and p99 latency per turn, and the peak resident memory of the server and its child processes (Linux).

The mock counts the model calls and tool calls it receives. The script prints the totals: each turn must cost two model calls and one tool call on both sides.

## Options

| Variable | Default | |
|---|---|---|
| `LEVELS` | `1 10 100` | concurrency levels |
| `TURNS` | `5` | messages per conversation |
| `LATENCY` | `0s` | time each model call takes |
| `ONLY` | | `fluxrt` or `langgraph` |
| `WORK` | a temp dir | where builds, logs, databases and `results.jsonl` go |

Needs Go, Python 3.10+, `curl` and `jq`. The LangGraph side installs its packages in a virtualenv inside `WORK`.

## Results

To be filled from a run on a dedicated machine. Write down the CPU, the RAM, the OS and the commit.

## Making it fairer

Open an issue or a pull request if you think one side is set up badly. The aim is a comparison both communities agree with, not a flattering one.
