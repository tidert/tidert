---
id: monitor
title: Monitor calls, sessions and spend
sidebar_label: Monitor
---

# Monitor calls, sessions and spend

The **Monitor** pages answer three questions: what is happening right now,
where did the money go, and what exactly did this agent do. The screenshots
show a gateway filled with invented demo data: six apps, fourteen users and
two months of calls. The script that makes it is in the repository, in
`docs-web/screenshots`.

The pages that sum a period have a period picker with a custom range, and
most have a **vs previous** switch that compares each figure with the period
before. The ranges fit the page: Usage goes from 24 hours to all time, Overview
from 7 days, Traces from 1 hour to 7 days.

## Attribute every call

The gateway always knows **who** called: the owner of the API key, or the
user named in the runtime's token. Everything else comes from request headers,
which the TideRT runtime sets for you and which any other client can send:

| Header | What it groups calls by |
| --- | --- |
| `X-Runtime-App-Id` | The app or product. Falls back to `X-App-Id`, then `X-Title`. |
| `X-Runtime-Session-Id` | One conversation. Falls back to `X-Session-Id`. |
| `X-Runtime-Run-Id` | One run of an agent inside a session. |
| `X-Runtime-Agent-Id` and `X-Runtime-Agent-Role` | Which agent made the call, in a multi-agent app. |
| `X-Runtime-End-User` | The end user behind a project identity, when one key serves many people. |
| `X-Runtime-Version`, `X-Runtime-Experiment`, `X-Runtime-Variant` | A release or an A/B test, compared on the Experiments page. |
| `traceparent` | Joins the call to an existing W3C trace. |

The older `X-TideRT-` prefix is still accepted for each of them.

Images, speech, videos, decisions and realtime sessions are filed by app,
session, run, agent and end user, as chat is. A decision that gets no answer is
recorded too, at no cost, with the reason.

## Overview

![The Overview: eight figures, spend per day, what needs attention, live calls, top users and apps](/img/gateway/overview.webp)

On a screen of 1280 × 720 or larger, the Overview fits without scrolling.

The top row sums the period, each figure compared with the period before when
**vs previous** is on:

| Figure | What it counts |
| --- | --- |
| Spend | What the calls were billed. |
| Requests | Calls that went through the gateway. |
| Failed calls | Calls that ended in an error, and their share of all calls. |
| Avg latency | The average time of a call, the provider's answer included. |
| Tokens | All the tokens, with the output under them. Hover the card for the input, the output and what was read from cache. |
| From cache | The share of input tokens read from the provider's cache, and how many tokens that is. |
| Active users | People who made at least one call. |
| Tool calls | Tool calls and how many failed, counted from traces. |

The gateway measures every figure on its own, except **Tool calls**: it learns
about tools from the traces an app sends (`POST /v1/traces`, OpenTelemetry).
The TideRT runtime sends them by itself; with no trace received the card shows
a dash, never 0. Traces are kept 7 days by default
(`TIDE_GATEWAY_TRACES_RETENTION_DAYS`): over a longer period the card says
since when it counts.

Below, **Spend per day** sits next to **Needs attention**, which lists only
what calls for an action: a failing health check, a blocked provider key,
a spend cap past 80 % or reached, users whose spend yesterday was far from
their usual level over the 14 days before, then the failure causes still open
in the period, most frequent first. Each opens what it is about. Its last line
opens three sheets:

- **Health** – the gateway's own services and the state of each provider key.
- **Spend cap** – progress towards the gateway-wide cap, where it is set or
  turned off (`TIDE_GATEWAY_GLOBAL_COST_CAP_USD`).
- **Anomalies** – the users whose spend moved, with how far.

The bottom row shows **Live**, the **top 5 users by spend** and the **top 5
applications**. Live shows the calls in progress, the calls per minute and the errors over
the last 60 seconds, and lists the conversations at work: a conversation shows as
soon as its first call starts, and stays for 5 minutes after its last one. The
gateway pushes this view every second from memory, so it costs nothing on the
path of a call. With several instances on one PostgreSQL database, each
instance shares its part through the database only while someone is watching,
and the view adds them up. The Sessions page lists every conversation, and
Usage every request.

![Live: calls in progress, calls per minute, errors and the conversations at work](/video/gateway/clip-live.mp4)

Before the first call, the Overview says what is missing. With no provider or
no model yet, it leads back to the setup. Once both exist, it gives the two
ways to make a first call, from code with `curl` or from an agent with `tide`,
and turns into the full page by itself when the call arrives.

## Traces

![The Traces list: one row per turn, with its user, app, session, duration, steps, errors and cost](/img/gateway/traces.webp)

A trace is one turn: the user's message and every model call and tool call it
caused. The list shows who, which app, how long, how many steps, how many
errors and what it cost. Filter it by user, app, session, model or errors only,
or search inside the recorded content.

The **Tools**, **Models**, **Failures** and **Feedback** tabs above the list
regroup the same calls: which tools fail or flood the context, which models are
slow, every failed step, and the ratings users gave.

**Tools** lists every tool the agents called, with how often, how often it
failed, how much context its result added to the next model call and how long
it took. **What to look at first** names a tool that fails often, loops,
floods the context or does not exist.

![The Tools tab: every tool, its failures, the context it adds and its latency](/img/gateway/traces-tools.webp)

**Failures** groups the failed steps by cause: what failed, why, how many
times, in how many conversations and for how many users, and since when. Each
cause can be marked resolved; if it fails again after that, it shows as
**Regressed**. **Latest** opens the last trace where it happened.

![The Failures tab: failed steps grouped by cause, each cause opening on its failures](/video/gateway/clip-failures.mp4)

### One trace

![A trace: the waterfall of model and tool calls, a failed tool call opened, then the context and the cost of the turn](/video/gateway/clip-trace.mp4)

The header sums the turn and points out what stands out: failures, a tool
called many times, the share of input read from cache, the peak context and the
slowest call. The waterfall shows each step on a time axis, with its cost and
how much context it added. Click a step to see its input and output (when
`TIDE_GATEWAY_TRACES_CONTENT=true`).

The play button replays the turn, at 2× by default: the steps appear in the
order they ran, the totals above count up with them, and the **Context** lanes
show what each agent's next model call receives. Pause, restart, or pick a
speed from 0.5× to 8×. **Errors only** keeps the steps that failed.

![Replaying a trace: steps appear in the order they ran, with the context of each agent](/video/gateway/clip-replay.mp4)

The **Context** tab plots the context sent on each model call against the
model's window:

![Context sent on each model call](/img/gateway/trace-context.webp)

The **Cost** tab splits the money by agent, by model, and between fresh input,
cache reads, cache writes and output:

![Cost split by agent, by model and by token kind](/img/gateway/trace-cost.webp)

**Add this turn to a dataset** saves it for later analysis, and **Export JSON**
downloads the whole trace.

## Sessions

![Sessions: one row per conversation](/img/gateway/sessions.webp)

A session is a whole conversation: all the traces sent with the same
`X-Runtime-Session-Id`. The list shows its user, app, turns, agents, tokens,
cost and errors.

A session page starts with **why it cost what it cost**: the split between the
answers the user saw and the calls the agent made for itself (summaries, titles),
what could be saved, and whether the cache worked.

![A session: what the cost is made of, and what could be saved](/img/gateway/session.webp)

Below, the context sent on every call over the whole conversation, the cost of
each message, and every model call in order:

![Context over the conversation and every model call](/img/gateway/session-2.webp)

## Usage

![Usage: billed amount, provider cost, margin and cost per request](/img/gateway/usage.webp)

Usage is the accounting view, refreshed every minute: what your users were
billed, what the providers charged, the margin between them, and the cost per
request. Then timelines and top lists by user, provider and model, latency
percentiles per provider, errors per provider and an hour-by-weekday heatmap.
Every table can be exported.

### What each call earned

Every call keeps three amounts: what the provider charged, the margin added on
top, and the price billed to the user. In a trace, a model call shows them as
**Provider cost**, **Margin** with its percentage, **Billed**, and **Cost
from**: the provider's bill when the provider reported what it charged, the
price list otherwise. The **Every request** table shows what each call earned
under its cost, and its total over the filters.

The admin API gives the same amounts, as `cost_usd` (billed),
`upstream_cost_usd` (what the provider charged) and `margin_usd` (the
difference):

| Endpoint | Where |
|---|---|
| `GET /admin/usage/summary` | `totals`, over the period |
| `GET /admin/usage/requests` | each item, and `summary` |
| `GET /admin/usage/top-models`, `GET /admin/usage/top-providers` | each row |
| `GET /admin/usage/by-month` | each month |
| `GET /admin/usage/timeline` | `metric=upstream_cost_usd` or `metric=margin_usd`, per day |

A call's trace span carries `gateway.cost.usd`, `gateway.cost.upstream_usd`,
`gateway.cost.margin_usd`, `gateway.cost.markup_percent` and
`gateway.cost.source` (`provider` or `price_list`); calls recorded before this
version have the first two only. These amounts are written with the call's
usage, after the answer has left, so they add no time to a call. A user reading
their own traces through `/v1/traces` sees only `gateway.cost.usd`, the price
they were billed.

Each amount is rounded to six decimals, and the margin is the difference of
the two rounded amounts, so billed = provider cost + margin on every row shown.

Each call's duration and the time to its first streamed token are kept to the
nanosecond, and averages and percentiles are computed from those exact values.
`GET /admin/usage/latency-stats` and `GET /v1/usage/me/latency-stats` return
them as `p50_ns`, `p95_ns`, `p99_ns`, `max_ns` and `first_token_p50_ns`,
`first_token_p95_ns`, `first_token_p99_ns`, next to `p50_ms`, `p95_ms`,
`p99_ms` and `max_ms`, the same values rounded to whole milliseconds. Calls
recorded before this version kept only whole milliseconds, cut rather than
rounded, and are counted as such.

`GET /admin/usage/pivot` and `GET /v1/usage/me/pivot` (the caller's own calls,
by app, agent, model and time only) cross two dimensions with `row`, `col` and
`value`. Days, hours, weeks and months are cut in UTC and written in RFC 3339,
like `2026-12-26T00:00:00Z`. A rate or an average (`avg_latency_ms`,
`cost_per_request`, `error_rate`) is computed over all the calls of a cell or a
total, and the answer says so with `ratio` and gives the `unit`; average time
counts successful calls only. Rows and columns come biggest first, time in
order. Past `max_rows` or `max_cols` (30 by default, up to 200), `hidden_rows`
and `hidden_cols` say how many were left out; with `others=1` they are gathered
in a row and a column named `__other__`, so every total matches its cells.

![Tokens by provider and by model, cost timeline and latency per provider](/img/gateway/usage-2.webp)

## Users

![Users: everyone the gateway served, with their plan](/img/gateway/users.webp)

Every person who made a call, with their plan, their wallet and when they were
first and last seen. A user's page shows their quota counters for every window,
lets you move them to another plan or reset their counters, and projects their
spend for the rest of the period.

![One user: plan, live quota counters and prepaid wallet](/img/gateway/user.webp)

## Apps

An app is the product a call comes from: a support assistant, a sales agent, an
internal copilot. The gateway reads it from the request headers, in this order:

| Header | Who sends it |
| --- | --- |
| `X-Runtime-App-Id` | The TideRT runtime, for every call its agents make. |
| `X-App-Id` | Any other client: an OpenAI SDK, a script, `curl`. |
| `X-Title` | Clients that already send it for OpenRouter. |

Chat, Messages, Responses and embeddings calls read the three headers; audio
calls read `X-Runtime-App-Id` only. A call with none of them counts in every
total, but in no app.

**Tag an app** gives the header ready to paste for TypeScript, Python and
`curl`, pointed at this gateway and at one of its models:

![Tag an app: the X-App-Id header in TypeScript, Python and curl](/img/gateway/dialog-tag-app.webp)

### Every app

![Apps: spend, requests, tokens, cost per call, users, agents, sessions and latency per app](/img/gateway/apps.webp)

The cards sum the period: how many apps were active, what their calls were
billed and the cost of a call on average, how many calls carried an app, and
their input and output tokens.

The table has one row per app, sorted by spend: its share of the spend, its
requests, its tokens with the input and output, the cost of a call, its users,
agents and sessions, its average latency and its last call. Click a column to
sort by it. The icon at the end of a row opens the app in the Pivot table.

### One app

![One app: opened from the list, then the chart switched to requests and the view narrowed to one user](/video/gateway/clip-app.mp4)

| Card | What it counts |
| --- | --- |
| Spend | What the app's calls were billed, and the cost of a call. |
| Requests | Its calls, and how many models served them. |
| Tokens | Input and output tokens. |
| From cache | The share of input tokens read from the provider's cache. |
| Avg latency | The average time of a call. |
| Success rate | The calls that ended without an error, with the failed ones and the users. |

**Daily activity** draws the spend, the requests or the tokens of each day.
**Models used** ranks the models on the same measure, with their share.

**Top users** lists who uses the app. **Scope** narrows the whole page to one
person: the cards, the chart, the models, the agents and the requests. The
filter stays in the address, so a link keeps it; the cross next to it removes
it.

**Top agents** shows the agents the calls came from, with their requests,
tokens, spend and latency. It appears once the app has agent calls.

**Conversation depth** counts the calls of each conversation: how many
conversations, how many ended after one call, the average, the median, the
95th percentile and the longest. A longest conversation above 50 calls is
highlighted: an agent may be looping. It appears once the app has
conversations, that is calls sent with a session id.

![Recent requests: time, user, provider, model, session, tokens, latency, cost and status](/img/gateway/app-requests.webp)

**Recent requests** lists the app's last 25 calls: who made it, the provider
that served it and the model as it was called, the conversation it belongs to,
its tokens with the part read from cache, its latency, its cost, and **OK** or
the error. A session opens on the Sessions page.

**Open in Pivot** takes the app to the Pivot table, to cross it with any other
dimension. The period is the one picked at the top right, the same as on the
other pages.
