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

Compiles as-is. The brain calls the provider directly with your key; on a runtime connected to a TideRT gateway, use a model the gateway serves instead (see [where the model runs](../../language/03-agents.md#where-the-model-runs-directly-or-through-your-gateway)).

```yaml
app:
  app_id: kb_assistant
  name: Knowledge Assistant
runtime:
  mode: conversation
  entry_agent: main
agents:
  - id: main
    system_prompt: |
      Answer from the knowledge bases: query for relevant passages, then write
      the answer from what you retrieved. Ingest new documents when asked.
    brain:
      provider: openai
      backend: openai_compat
      model: gpt-4.1
      config:
        api_key: "{{secret.OPENAI_API_KEY}}"
        base_url: https://api.openai.com/v1
tools:
  modules:
    rag: {}
  capabilities:
    grant:
      - module: rag
        tools: [query, create_knowledge_base, ingest, ingest_file, list_knowledge_bases]
```

## Chroma vector backend

Use a Chroma server with the v2 HTTP API and array metadata support (the
integration fixture uses `chromadb/chroma:1.5.9`). TideRT computes embeddings;
Chroma stores the vectors and performs cosine retrieval. Hybrid retrieval uses
TideRT's local BM25 index, rebuilt from stored documents when necessary.

```yaml
tools:
  modules:
    rag:
      config:
        backend:
          type: chroma
          url: http://localhost:8000
          tenant: default_tenant
          database: default_database
          # Optional, for authenticated deployments:
          # api_key: "{{secret.CHROMA_API_KEY}}"
```

The Chroma URL is required; set it explicitly to avoid contacting the
TideRT runtime on its default port (8000).
The tenant and database must exist; use a dedicated database for TideRT.
The backend honors the runtime egress guard; in managed environments configure
a reachable HTTPS endpoint rather than a loopback/private address.
For a local disposable integration environment:

```sh
docker run --rm -p 127.0.0.1:8001:8000 chromadb/chroma:1.5.9
# In another terminal, from runtime/:
CHROMA_URL=http://localhost:8001 go test ./internal/infrastructure/modules/rag -run '^TestChroma_' -count=1
# Optional daemon scenario with scripted model and deterministic embeddings:
make build
CHROMA_URL=http://localhost:8001 TIDE_E2E_BIN=$PWD/bin go test -tags e2e ./e2e -run '^TestKnowledge_ChromaIndexAFolderThenAnswerFromIt$' -count=1
```

The same settings (`type`, `url`, `tenant`, `database`, optional `api_key`)
can instead be set under `knowledge.vector` in the runtime configuration,
so apps without a backend override use Chroma automatically.

## Related

- Longer YAML / concepts: [Knowledge bases](../../language/37-rag.md)
- Shared vector store: [Runtime configuration](../../deployment/runtime-config.md)
