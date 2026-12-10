---
id: background
title: Background agents
sidebar_position: 11
---

# Background agents

An agent can work without anyone chatting with it: on a schedule, when your
system calls a webhook, when a feed publishes, or when a message arrives on
Telegram, WhatsApp or Discord.

```yaml
runtime:
  mode: background

agents:
  - id: main
    role: worker
    system_prompt: You triage alerts and say which ones need a person.

tools:
  modules:
    channels:
      config:
        providers:
          alerts:
            adapter: webhook
            activation:
              agent: main
              message: "New alert: {{event.payload.title}}"
          morning:
            adapter: cron
            config:
              schedule: "0 9 * * 1-5"
              timezone: Europe/Paris
            activation:
              agent: main
              message: "Morning check: anything urgent since yesterday?"
```

Each entry under `providers` is a source of events: its `adapter`, the
adapter's `config`, and an `activation` that turns each event into a turn of
the agent. An app in `mode: background` needs at least one.

## Turn the background service on

Background agents run in a service the runtime starts next to itself,
`fluxrt-background`, shipped in the same release. Turn it on in the runtime's
configuration:

```yaml
background:
  manage: true
  ops_url: http://127.0.0.1:8090    # where the service listens
  public_url: https://hooks.example.com   # the address the outside world calls for webhooks
```

## Adapters

| `adapter` | Fires | `config` |
| --- | --- | --- |
| `cron` | On a schedule | `schedule`: a 5-field cron expression, always quoted (`"*/10 * * * *"`); `timezone` (`Europe/Paris`) |
| `webhook` | When your system POSTs to the app's URL | `auth`: `none`, `api_key` (with `api_key`, `api_key_header`) or `signature` (with `signature_secret`, `signature_header`, `signature_scheme`: `generic`, `github`, `stripe`, `slack`, `shopify`…); `max_payload_bytes` |
| `rss` | When a feed publishes an item | `url`; `interval` (seconds) |
| `telegram` | On a message to your bot | `token` (from @BotFather); `interval` |
| `discord` | On a message to your bot | `token`; `intents` |
| `whatsapp` | On a WhatsApp message (Meta Cloud API) | `inbound_path`, `verify_token`, `app_secret`, `access_token`, `phone_number_id` |

Give tokens and secrets with `{{env.NAME}}` (allowed in `apps.env.allow`),
never inline.

### The webhook's address

Each user of an app gets their own webhook address,
`<public_url>/hook/<app_id>/<token>`: the token identifies the user and is
the credential. The runtime gives it for the calling user:

```bash
curl http://127.0.0.1:8000/api/apps/my-alerts/channels/health -H "Authorization: Bearer $TOKEN"
```

```json
{ "app_id": "my-alerts", "webhook_base_url": "https://hooks.example.com", "webhook_path": "/hook/my-alerts/…" }
```

A POST to that address answers `202` and starts the agent with the request's
JSON body as `event.payload`.

## Activation

| Field | What it does |
| --- | --- |
| `agent` | The agent that handles the event (`default_agent` when omitted). |
| `message` | The turn's input, a template (below). |
| `session` | `per_event` (a new conversation each time), `shared` (one conversation per source, e.g. per Telegram chat), or a template that computes the conversation's id. |
| `reply` | `auto` (send the final answer back to the source), `stream`, `explicit`, or `none`. |
| `context` | Extra text for this turn. |
| `model` | Another model for this turn. |
| `filter` | Conditions on the event (`field` with `equals`, `not_equals`, `contains`, `gt`, `lt`); an event that fails one is dropped without a turn. |
| `route` | Picks the agent from a field of the event (`field`, then `rules` of `match`/`default` and `agent`). |

### Templates

`{{…}}` reads the event:

| Path | What it is |
| --- | --- |
| `event.message` | The text a user sent, on `telegram`, `discord` and `whatsapp`. |
| `event.payload.*` | The adapter's data: a webhook's JSON body; for `cron` `scheduled_for`, `timezone`, `fire_count`; for `rss` `title`, `link`, `summary`. `{{event.payload}}` alone gives it all as JSON. |
| `event.provider`, `event.adapter`, `event.source`, `event.timestamp` | Where and when the event came from. |

A path that does not exist renders as nothing. `{{secret.*}}` and `{{env.*}}`
are refused in activation templates, so an event can never print a secret.

## Limits

| Field of `channels.config` | Default |
| --- | --- |
| `max_turns` | 30 turns per activation |
| `timeout` | 120 seconds per activation |
| `history_limit` | 200 messages kept in a shared conversation |

A provider also takes `max_concurrent` (5 activations at once) and
`enabled: false` to pause it.
