"""The benchmark agent built the usual way with LangGraph.

A FastAPI server, a LangGraph ReAct agent, a SQLite checkpointer so that a
conversation survives a restart (TideRT keeps its sessions on disk too), and
one HTTP tool. The model is the same mock as for TideRT.

    uvicorn server:app --host 127.0.0.1 --port 8200
"""

import os

import httpx
from contextlib import asynccontextmanager
from fastapi import FastAPI
from langchain_core.tools import tool
from langchain_openai import ChatOpenAI
from langgraph.checkpoint.sqlite.aio import AsyncSqliteSaver
from langgraph.prebuilt import create_react_agent
from pydantic import BaseModel

MOCK = os.environ.get("MOCK_URL", "http://127.0.0.1:9101")
DB = os.environ.get("LANGGRAPH_DB", "langgraph-bench.db")

http = httpx.AsyncClient(timeout=30)


@tool
async def lookup(url: str) -> str:
    """Fetch a URL and return its body. Use it to check stock and prices."""
    r = await http.get(url)
    return r.text


model = ChatOpenAI(model="mock", base_url=MOCK + "/v1", api_key="bench", streaming=True)
state = {}


@asynccontextmanager
async def lifespan(_: FastAPI):
    async with AsyncSqliteSaver.from_conn_string(DB) as saver:
        state["agent"] = create_react_agent(
            model,
            [lookup],
            prompt="You are a shop assistant. Check stock with the lookup tool before you answer.",
            checkpointer=saver,
        )
        yield


app = FastAPI(lifespan=lifespan)


class Turn(BaseModel):
    message: str


@app.post("/threads/{thread_id}/turn")
async def turn(thread_id: str, body: Turn):
    out = await state["agent"].ainvoke(
        {"messages": [("user", body.message)]},
        {"configurable": {"thread_id": thread_id}},
    )
    return {"reply": out["messages"][-1].content}


@app.get("/ready")
async def ready():
    return {"ok": True}
