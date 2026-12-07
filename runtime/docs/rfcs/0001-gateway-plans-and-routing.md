# RFC 0001: Gateway plans and routing

Status: accepted (2026-12-04). Implementation: two changes, gateway then dashboard (section 9).

## 1. Summary

A plan is the one way to group callers of the gateway. It says what they may spend (limits, written as
JSON) and, where a model is served by several providers, which of those providers serve them. Credential
categories go: they said the same thing through a detour (a tag on each key, a list of tags on each plan).
A fresh install holds no plan, no category, no limit and no name: the operator declares everything, and
whatever is not declared does not limit or redirect anyone.

## 2. Motivation

The need is simple to state: "for `claude-sonnet`, users on the free plan go through provider A, paying
users through provider B". Today it takes three hops: a route points to a credential, the credential
carries a category, the plan lists allowed categories. The plan editor needs a long warning to explain it,
and the defaults (`free`, `pro`, `enterprise` categories, a free-tier limit template) are one product's
choices shipped to everyone. Two smaller issues come with it:

- When the per-plan cache finds no credential for a plan at start-up, the plan is let through
  unrestricted (a guard against blocking traffic on a database hiccup). A free plan may then reach paid keys.
- A typo in a plan's limits (`"request"`, `"per_mounth"`) is accepted in silence and the limit does not exist.

## 3. Model

| Concept | Holds | Declared in |
|---|---|---|
| Provider | its base URL, its failure policy | Providers |
| Credential | a key of a provider | Credentials |
| Model | an alias callers send, its default provider, prices, description | Models |
| Route | alias → provider + credential + upstream model id + priority, **and the plans it serves** | Routing, and the model's page |
| Plan | limits (JSON), optional storefront (prices, Stripe), its routes in read-only | Plans |
| Assignment | a user (and, optionally, an API key) → a plan; the wallet | Users, API keys |

Rules:

- A route with no plan serves everyone. A route with plans serves callers on those plans only.
- A caller with no plan is not filtered and has no limit: grouping callers is the operator's choice
  (a default plan, assigned to new users, is how free users get one).
- A wallet belongs to the user, with or without a plan.

## 4. Limits stay JSON, validated

A plan's limits stay one JSON document: nothing in the interface hard-codes which limits exist, and a new
metric is a new key. A new plan starts from `{}`. Every key is checked against a published JSON Schema
(`GET /admin/schemas/quota`) on save, for a plan and for a per-user override; an unknown key is refused
with the closest known one ("`request` does not exist: did you mean `requests`?"). The editor uses the
same schema for completion and inline errors.

```json
{
  "requests": { "per_minute": 60, "per_day": 1000 },
  "cost_usd": { "per_month": 10 },
  "concurrent_sessions": 5
}
```

## 5. Failure policy belongs to the provider

What categories also carried (failures before a key is set aside, cooldown, attempts, racing two keys) is
about the reliability of a provider, not about who may use it. It moves to the provider, with neutral
defaults (3 failures, 30 s, 3 attempts, no race) that a provider may change.

## 6. No added latency

On every call today, the plan filter looks each candidate route up in a per-plan `sync.Map` (about 20 ns
per route). After this change the plans of a route are loaded with the route, by the same query and in the
same in-memory cache (`ResolveAllRoutesForAlias`); the filter is "the route's plan list is empty or holds
the caller's plan", a scan of one to three strings. No query, cache or lock is added; one cache, its
refresher and its cluster sync go away. Validation and failure policies act when something is saved,
never during a call. The gateway overhead benchmark in CI guards it.

## 7. The dashboard

Removed:
- the Categories page; the category of a credential; the "by category" view and the bulk creation by
  category on Models;
- in the plan editor, "Restrict to specific credential tiers" and its warning; the pre-filled limits.

Added:
- on each route (Routing, and the list of providers on a model's page): **Plans**, a multi-select of the
  plans that exist; empty means everyone;
- in the plan editor: the limits JSON with completion, inline validation and a short reference of the keys;
  "This plan goes through…", the routes it reaches, read-only;
- in a provider's form: its failure policy;
- **Route preview**: pick a model and a plan (or a user) and see the routes the gateway would consider, in
  the order it would try them, and why one is left out. It runs the router's own filter and order on the
  current configuration, outside any request;
- on an API key, optionally: a plan.

## 8. Moving an existing install

- Each route gets exactly the plans that reached it: a plan is ticked on a route when its allowed categories
  held the category of the route's credential; a route no plan restricted stays open to everyone.
- Each category's failure policy goes to the providers of its credentials (the most cautious one when a
  provider had credentials in several categories).
- Wallets held by the implicit "Wallet only" plan move to their users; that plan is removed once nothing
  refers to it.
- Nothing else of the operator's is created or deleted. Categories are dropped once moved.

## 9. Delivery

1. Gateway: route plans, the filter, failure policy on providers, validated limits and their schema,
   wallets without a plan, the migration, the route preview endpoint, with tests on ids that hold `:`,
   `#` and `/`.
2. Dashboard: the pages above, each with a test of what it shows.

Later, opt-in: plans and routes declared in a file the gateway reads at start-up, through the same admin
API, for installs kept in Git.
