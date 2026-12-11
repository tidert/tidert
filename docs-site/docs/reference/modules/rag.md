---
id: rag
title: rag Module
sidebar_label: rag
sidebar_position: 15
description: Self-hosted knowledge bases - ingest, query, reindex.
---

# rag

Knowledge bases you host yourself: ingest documents, then retrieve relevant
passages at query time (hybrid BM25 + semantic). Reach for this when you want
control over the vector backend and chunking.

:::tip Exact tools and parameters
**`catalog.describe_module rag`** returns the real tools and every parameter,
from the live registry - the authority for what actually runs.
:::

Tools, at a glance: `create_knowledge_base`, `list_knowledge_bases`,
`knowledge_base_stats`, `delete_knowledge_base`, `ingest`, `ingest_file`,
`ingest_directory`, `query`, `reindex`, `index_stats`, `migrate_embeddings`.

## Gotchas

- `query` retrieves; it does **not** write the answer. The agent's own model
  writes the answer from what `query` returned.
- Database/web sources are configured on the module and driven by the indexer as
  background indexing - that's config, not agent tool calls. `auto_index.schedule`
  is a cron string handled by the indexer directly.

## A working app

Compiles as-is. The brain uses a TideRT gateway model (the default - no API key of your own needed); see the note below to use your own key or a local model instead.

```yaml
app:
  app_id: kb_assistant
  name: Knowledge Assistant
runtime:
  entry_agent: main
agents:
  - id: main
    system_prompt: |
      Answer from the knowledge bases: query for relevant passages, then write
      the answer from what you retrieved. Ingest new documents when asked.
    brain:
      provider: openai
      backend: openai_compat
      model: kimi-k2.7-code   # a model the TideRT gateway serves
      config:
        api_key: placeholder  # ignored in gateway mode
tools:
  modules:
    rag: {}
  capabilities:
    grant:
      - module: rag
        tools: [query, create_knowledge_base, ingest, ingest_file, list_knowledge_bases]
```

## Related

- Longer YAML / concepts: [RAG](../../language/37-rag.md)
