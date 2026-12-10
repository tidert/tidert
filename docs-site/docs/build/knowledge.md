---
id: knowledge
title: Knowledge base
sidebar_position: 12
---

# Knowledge base

The `rag` module gives an agent knowledge bases: it ingests files, folders and
websites, then searches them and answers with citations.

```yaml
agents:
  - id: main
    role: worker
    system_prompt: |
      Answer from the knowledge base. Search with rag.query first and cite the
      sources. When the answer is not in it, say so.
    modules:
      - rag: [query, list_knowledge_bases]

tools:
  modules:
    rag:
      config:
        backend:
          type: qdrant
          url: localhost:6334
        embedding_model: minilm-l12
        chunking: { strategy: recursive, size: 500, overlap: 50 }
        pipeline: { final_top_k: 5 }
        citations: { enabled: true }
```

## What it needs

| | |
| --- | --- |
| A vector store | `backend.type`: `qdrant` (`url`, `api_key`), `pgvector` (`dsn`), or `elasticsearch` (`url`, `api_key`, `index_name`). |
| Embeddings | Computed on the runtime's machine by the embeddings worker (`fluxrt-worker-embeddings`, in the Linux release) with `embedding_model`, `minilm-l12` by default. |

## The agent's tools

| Tool | What it does |
| --- | --- |
| `query` | Searches a knowledge base: hybrid search (keywords and meaning), and citations. |
| `create_knowledge_base`, `list_knowledge_bases`, `knowledge_base_stats`, `delete_knowledge_base` | Manages the app's knowledge bases. |
| `ingest`, `ingest_file`, `ingest_directory`, `ingest_website` | Adds text, a file, a folder or a website. |
| `reindex`, `index_stats` | Rebuilds an index, reads its size. |

Give an agent that only answers questions `query` and `list_knowledge_bases`,
as above: `delete_knowledge_base` and `reindex` are high-risk tools.

## Settings

| Key | What it does |
| --- | --- |
| `chunking` | How documents are cut: `strategy` (`recursive`…), `size`, `overlap` (characters). |
| `pipeline` | `final_top_k`: how many passages a search returns; `bm25_weight` and `semantic_weight`: the share of keyword and meaning search. |
| `citations` | `enabled`: answers carry their sources. |
| `default_knowledge_base` | The base used when the agent names none. |
| `sources`, `auto_index` | Folders to ingest by themselves (`sources: [{name, type, path, extensions, knowledge_base}]`), at start (`auto_index.on_start`) or on a schedule (`auto_index.schedule`). |
| `max_knowledge_bases`, `max_documents` | Limits per app. |

## From your product

Your product reads the knowledge bases its users can reach, and searches one,
through the developer API:

```bash
curl http://127.0.0.1:8000/v1/knowledge -H "Authorization: Bearer $KEY" -H "Runtime-User: alice"
curl http://127.0.0.1:8000/v1/knowledge/$KB/search -H "Authorization: Bearer $KEY" -H "Runtime-User: alice" \
  -H "Content-Type: application/json" -d '{"query":"refund policy","top_k":5}'
```

`top_k` is 8 by default, 20 at most.
