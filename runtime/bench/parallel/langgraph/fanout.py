import argparse
import asyncio
import json
import operator
import os
import resource
import tempfile
import time
from importlib.metadata import version
from typing import Annotated, TypedDict

from langgraph.checkpoint.memory import InMemorySaver
from langgraph.checkpoint.sqlite.aio import AsyncSqliteSaver
from langgraph.graph import START, StateGraph
from langgraph.types import Send


class Overall(TypedDict):
    agents: int
    results: Annotated[list[str], operator.add]


class Worker(TypedDict):
    item: int


def burn(seconds: float) -> None:
    end = time.perf_counter() + seconds
    while time.perf_counter() < end:
        pass


def build(steps: int, wait: float, cpu: float, saver):
    async def plan(state: Overall):
        return {}

    async def worker(state: Worker):
        for _ in range(steps):
            await asyncio.sleep(wait)
            burn(cpu)
        return {"results": [f"done {state['item']}"]}

    def fan_out(state: Overall):
        return [Send("worker", {"item": i}) for i in range(state["agents"])]

    g = StateGraph(Overall)
    g.add_node("plan", plan)
    g.add_node("worker", worker)
    g.add_edge(START, "plan")
    g.add_conditional_edges("plan", fan_out, ["worker"])
    return g.compile(checkpointer=saver)


def max_rss_kb() -> int:
    return resource.getrusage(resource.RUSAGE_SELF).ru_maxrss


async def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--agents", type=int, default=1000)
    ap.add_argument("--steps", type=int, default=4)
    ap.add_argument("--wait-ms", type=float, default=250)
    ap.add_argument("--cpu-ms", type=float, default=0)
    ap.add_argument("--checkpointer", choices=["sqlite", "memory"], default="sqlite")
    args = ap.parse_args()

    with tempfile.TemporaryDirectory() as tmp:
        if args.checkpointer == "sqlite":
            cm = AsyncSqliteSaver.from_conn_string(os.path.join(tmp, "bench.db"))
        else:
            cm = None
        saver = await cm.__aenter__() if cm else InMemorySaver()
        try:
            graph = build(args.steps, args.wait_ms / 1000, args.cpu_ms / 1000, saver)
            rss0 = max_rss_kb()
            start = time.perf_counter()
            out = await graph.ainvoke(
                {"agents": args.agents, "results": []},
                {"configurable": {"thread_id": "bench-parallel"}, "max_concurrency": args.agents},
            )
            wall = time.perf_counter() - start
            rss1 = max_rss_kb()
        finally:
            if cm:
                await cm.__aexit__(None, None, None)

    print(json.dumps({
        "runtime": "langgraph " + version("langgraph"),
        "agents": args.agents,
        "steps": args.steps,
        "wait_ms": args.wait_ms,
        "cpu_ms": args.cpu_ms,
        "cores": 1,
        "wall_s": round(wall, 3),
        "completed": len(out["results"]),
        "rss_per_agent_kb": round((rss1 - rss0) / args.agents, 3),
        "durable": "SQLite checkpointer" if args.checkpointer == "sqlite" else "in memory",
    }))


if __name__ == "__main__":
    asyncio.run(main())
