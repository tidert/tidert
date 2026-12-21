---
slug: why-agents-break-in-production
title: "Our AI agents kept breaking in production. So we built the runtime we needed."
authors: [paul]
tags: [launch, agents, open-source]
description: "Two years of shipping AI agents to real users, the three things that always broke, and the open-source Go runtime we built so nobody has to rebuild them again."
---

For two years we shipped AI agents to real customers. Every project started the same way: a framework, a model, a demo that felt like magic. And every project ended up in the same place, weeks later, rebuilding the same things around the framework.

This post is about those things, why they matter more than the model, and what we built so we never have to rebuild them again. It's called **TideRT**, it's written in Go, and it's open source under Apache-2.0.

<!-- truncate -->

## The demo works. Then real users arrive.

An agent in a notebook talks to one person for ten minutes. An agent in production talks to hundreds of people, for hours, while servers restart and tools time out. Three things broke on us, every single time.

**1. Long conversations fall apart.** Sooner or later the history no longer fits in the model's context window. The usual fix is to stop, summarize everything, and continue. While that summary runs, often tens of seconds with a large model, the agent just waits, and so does the user. Or the history is cut, and the agent forgets what it was doing.

**2. You can't see what happened.** A user says "it gave me a wrong answer yesterday". Which model call? Which tool? What did that tool return, and how much of the context did it eat? Without a trace of every step, you're guessing.

**3. You don't know what it costs.** The model bill arrives once a month, as one number. Which customer, which agent, which conversation cost what? If you sell an agent to businesses, that's your margin.

None of this is about prompts or models. It's the boring backend around them. And it's where most of our time went.

## What we built

TideRT is the backend we kept rebuilding, done once, properly: one runtime that runs on a plain Linux VM, with your models and on your servers.

- **The log is the agent.** Every conversation is an append-only log of events: messages, model calls, tool calls, approvals. The state of a session is rebuilt from it. A crash or a restart loses nothing, and any conversation can be replayed step by step.
- **Context that doesn't block.** Instead of one big summary when the window is full, TideRT can summarize the history in small passes in the background while the agent keeps working (`hot_path: slide`). The agent never stops to wait for a summary, and the most recent messages stay word for word.
- **Every step, traced.** The gateway's dashboard shows each conversation as a trace: every model call and tool call, its duration and cost, and how many tokens each tool result added to the context. Failures are grouped by cause.
- **Costs per customer.** The gateway tracks quotas, tokens and keys per customer, agent and session.
- **People stay in control.** An action can require a person's approval: the turn pauses until someone decides.
- **Your users, as they are.** Already signing people in with Supabase, Auth0, Clerk or Keycloak? Each user talks to your agents under their own identity, and your tools run with their token.
- **Everything else you'd build anyway.** HTTP API with a live event stream, MCP tools, a knowledge base, channels, sandboxed commands. One Go daemon, SQLite or Postgres, no Kubernetes required.

Agents are described in a YAML manifest that lives in Git next to your code: model, roles, tools, and the actions that need approval.

## Does the non-blocking part actually matter?

We measured it. We took 30 long public coding-agent sessions ([nebius/SWE-agent-trajectories](https://huggingface.co/datasets/nebius/SWE-agent-trajectories)), replayed them message by message, and replaced 3 % of tool results with large 30,000-token outputs, the kind a log dump or a big file read produces. Summary durations came from a real model.

- **Summarize when full, and wait:** the agent was blocked **22.7 %** of the time.
- **Sliding summaries in the background:** blocked **0 %** of the time.

That's not free. Part of the history can be missing from the view for a short while, before its summary lands, and the extra summary calls cost more: about 50 % more in that burst-heavy setup. We'd rather be upfront about that trade-off; the full method, the proofs and the numbers are in a paper we're finishing now.

## What TideRT is not (yet)

It's a young project. v0.5.0 is the first public release, the community is just starting, and there are rough edges we know about and surely some we don't. Linux is the main target; macOS and Windows run it too. If you try it and something breaks, that's exactly the feedback we want.

## Try it

```bash
curl -fsSL https://get.tidert.dev | bash
```

From nothing to a conversation with your own agent in about five minutes: the [quick start](https://github.com/tidert/tidert#quick-start) walks you through it.

## Build it with us

We want TideRT to become the best open-source runtime for agents in production, and that won't happen with one team. If you write Go, run agents in production, or care about docs and developer experience, there are [good first issues](https://github.com/tidert/tidert/issues?q=is%3Aopen+label%3A%22good+first+issue%22) waiting, and every pull request gets a real review.

And if an agent has ever broken on you in production, [tell us what happened](https://github.com/tidert/tidert/discussions). We read everything.

If you find the project useful, a ⭐ on [GitHub](https://github.com/tidert/tidert) is how other developers find it.
