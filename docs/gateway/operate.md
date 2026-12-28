---
id: operate
title: Alerts, analysis and settings
sidebar_label: Alerts and analysis
---

# Alerts, analysis and settings

## Alerts

![Alerts: rules, channels and what was sent](/img/gateway/alerts.webp)

An alert is a **rule** that the gateway checks in the background, and a
**channel** it tells when the rule crosses its threshold, and again when it is
back under.

**Channels** are a webhook, a Slack incoming webhook, or a Telegram bot (its
token from BotFather and the chat id to post in). **Send a test** checks a
channel right away. Their URLs and tokens are encrypted like provider keys.

**Rules** watch one of four things over a window of minutes:

| Watch | Fires when |
| --- | --- |
| Failed steps | Tool calls, model calls and turns that ended on an error reach the threshold. |
| Spend | What model calls cost reaches the threshold, in dollars. |
| Problems agents report | An agent reports a problem with its `report_problem` tool. Every new report is sent while the rule fires. |
| Bad ratings | Your application sends a rating of -1 to `/v1/feedback`. Every new one is sent while the rule fires. |

A rule can be limited to one app and can remind you every few minutes while
it stays above the threshold.

![The New alert rule dialog](/img/gateway/dialog-rule.webp)

Set `TIDE_GATEWAY_DASHBOARD_URL` to the dashboard's address so that each alert
links to the traces behind it. Rules are checked every 60 seconds
(`TIDE_GATEWAY_ALERTS_INTERVAL_S`). **What was sent** keeps every alert with
the channel's answer.

Failed steps, reports and ratings come from traces, so these rules do not
work with `TIDE_GATEWAY_TRACES=off`.

Through the API:

```bash
curl -X POST http://127.0.0.1:8002/admin/alerts/channels \
  -H "Authorization: Bearer $TIDE_GATEWAY_ADMIN_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name": "Ops webhook", "kind": "webhook", "secret": "https://hooks.example.com/tide-alerts"}'

curl -X POST http://127.0.0.1:8002/admin/alerts/rules \
  -H "Authorization: Bearer $TIDE_GATEWAY_ADMIN_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name": "Spend above $20 in an hour", "kind": "cost", "threshold": 20,
       "window_minutes": 60, "channel_id": 1, "repeat_minutes": 60}'
```

`kind` is `failures`, `cost`, `reports` or `bad_feedback`. For a channel, the
URL or bot token goes in `secret`; a Telegram channel also takes the chat id
in `target`.

## Analyze

### Pivot

![Pivot table: cost by user and app](/img/gateway/pivot.webp)

The **Pivot** tab of **Usage** crosses any two dimensions of every call: user,
app, agent, end user, API key, model, provider, the provider that answered,
kind of call, error, version, experiment, variant, hour, day, week or month.
Each cell shows calls, cost, cost per call, tokens, average time, errors, error
rate, cache hits or calls moved to another key, for the period chosen at the
top of the page and, if you like, for one user or one app.

The biggest rows and columns come first, days and hours in order, in UTC; past
30 of them, the rest are gathered in **Other**, so a total always matches its
cells. A total of a rate or an average is computed over all the calls it
covers, never added up; average time counts successful calls only. The pivot
you build is kept in the page address, so you can share it, and it exports to
CSV or JSON. The presets are the questions people ask most.

### Compare

![Compare: past traffic re-priced on other models, then speed and reliability per provider](/video/gateway/clip-compare.mp4)

Pick the model you use today and up to 20 others: the gateway reprices every
call that model really served in the period with each candidate's prices, the
way it bills: fresh input, cache reads and writes, output, audio, the price
tier that applies to the size of each call, and the token multiplier. You see
what the same work would have cost elsewhere, the difference with the model you
use today, the cost per call, and the latency and error rate each candidate had
on your own traffic.

**Speed and reliability, by provider** puts every provider that answered these
models side by side: calls and share, median and p95 time, time to the first
token, output tokens per second, errors, and calls it handed to another
provider. It marks the fastest, the quickest first token, the most tokens per
second and the fewest errors among the providers with enough calls (20 by
default, set on the page). Times count successful calls only.

Narrow it to one app or one user. A model with no price set, or missing from the
catalogue, is shown as such and never as free. Calls answered from the response
cache cost nothing on any model; web searches and images are not repriced. No
traffic is rerouted: a cheaper model can answer differently, so check its
answers, with a replay for instance, before you switch.

### Experiments

![Experiments: cost per message by version, and every experiment](/img/gateway/experiments.webp)

Calls sent with `X-Runtime-Version` are plotted as cost per message for each
release; calls sent with `X-Runtime-Experiment` and `X-Runtime-Variant` are
grouped by experiment and compared variant by variant.

### Datasets and replays

![Datasets: keep conversations as test cases](/img/gateway/datasets.webp)

A **dataset** is a set of past conversations kept as test cases. Add one from
a trace, a session, a failure or a bad rating with **Add to a dataset**.

A **replay** (enterprise) plays a dataset again on a new version of your
agent, and shows each message beside what it cost and did the first time.

## Audit

![Audit: every change, who made it, the fields sent and whether it went through](/img/gateway/audit.webp)

Every change made through the console or the admin API is written to the
audit log: who made it (the account or the key), what it touched (the object
and its id), the names of the fields sent, whether it went through, the
address it came from, the client, and the instance that served it. Attempts
that were refused, for a missing key or role, are kept too. Values are never
stored, so no key or secret reaches the log. Entries are only ever added.

The log covers the paths in `TIDE_GATEWAY_AUDIT_PREFIXES`: by default the admin
API, the internal API, API keys, projects and billing. It is written in the
background and adds nothing to model calls. Filter it by account, object,
text or refused changes, open an entry for its details, and export it.
Changes made before the log existed are not in it. The **Plan changes** tab
keeps the full history of every user's plan.

## Settings

![Settings, applied on the next request](/img/gateway/settings.webp)

**Settings > General** holds the settings saved in the database. A change
applies on the next request, on every instance, without a restart.

- **Response cache**, on by default: an identical call from the same caller,
  at temperature 0, without tools and not streamed, is answered again from
  memory, with `X-Runtime-Cache: hit` and no call to the provider. Turning it
  off also forgets what was cached.
- **Cache lifetime**, 300 s by default, from 10 s to one day. A shorter
  lifetime also applies to answers already cached.
- **Default margin** (enterprise): the margin added to models that have none
  of their own.

A value outside its bounds is refused, in the page and by the gateway.

How routes hand over to each other (timeouts, retries, races) is set per
[category](./models-and-routing.md#categories). The database and sign-in key
addresses are shown, redacted, but are set by environment variables.

### Diagnostics

![Diagnostics: health, reload and a test call](/img/gateway/diagnostics.webp)

**Settings > Diagnostics** (`/settings?tab=diagnostics`) answers two
questions without touching live traffic.

- **Is this gateway healthy?** It checks that the database answers (and how
  fast), that there is at least one active provider key and one model, and
  that stored keys can be decrypted. It also shows uptime, memory, CPU, the
  build and the instance that answered. Refreshed every 10 seconds.
- **Reload configuration** reads providers, keys, models, routes, plans and
  settings again from the database on this instance, for a change made
  directly in the database. Every instance also does it on its own every 30
  seconds. What could not be read is listed.
- **Test a call** sends one chat call to a model, through its first route by
  priority or through the route you pick, with an optional system prompt,
  max tokens and temperature. It skips quotas, failover and the response
  cache, so the answer is exactly the provider's. You see the provider, its
  model, the key used, the time, the tokens and the list price, or the
  provider's error and HTTP status. A provider that cannot be reached is
  reported as such, without a status. The provider bills the call, so it is
  recorded in Usage under your account with the kind `diagnostic`, and counts
  toward the gateway's spending cap, but not toward any plan quota.

**Routing** has the same test on each route, recorded the same way.
**Credentials** tests a key by listing the provider's models, which costs
nothing.
