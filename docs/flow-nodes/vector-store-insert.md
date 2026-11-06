# Vector Store Insert

Vector Store Insert embeds chunks of documents and keeps them in one of the workspace's vector stores, where [Vector Store Query](vector-store-query.md) and AI Agents find them.

Vector stores, pgvector, providers and limits are described in [Retrieval in Flows](../FLOWS-RAG.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Vector store (`store`) | Required. The store's name (or ID), in this workspace: up to 100 letters, digits, spaces, dots, `_` and `-`, starting with a letter or digit. Names ignore case. | none |
| Create the store when it is missing (`createStore`) | Off, a missing store fails the node. | on |
| Mode (`mode`) | `insert`, `upsert` or `replace` (see below). | `upsert` |
| Text (`text`) | Required. The chunk's text, at most 32,000 characters. | `{{ $json.pageContent }}` |
| Document ID (`documentId`) | The document the chunk is part of. Empty is a digest of the text. | `{{ $json.documentId }}` |
| Metadata (`metadata`) | An object, or name and value pairs, kept with the chunk unencrypted, for filters and citations. | `{{ $json.metadata }}` |
| Vectors (`vectors`) | `embed` embeds each chunk here; `item` takes the vectors an [Embeddings](embeddings.md) node put in the items. | `embed` |
| Vector field (`vectorField`) | With `item`: the field holding the vector. | `embedding` |
| Embedding Credential (`credential`) | With `embed`, required: an OpenAI, Voyage AI, Gemini, Mistral, Ollama or OpenAI-compatible Credential. | none |
| Embedding model (`model`) | With `embed`: the provider's embedding model. | `text-embedding-3-small` |
| Dimensions (`dimensions`) | With `embed`: for models that can shorten their vectors. | empty |

Modes:

- **insert** adds the chunks.
- **upsert** first archives the store's chunks of the documents the items bring, then adds the new ones. Run an ingest Flow again with upsert to refresh documents.
- **replace** archives everything in the store first.

Archived chunks are never deleted; they no longer match. A run's chunks are stored together or not at all, and one insert into a store runs at a time, so an upsert never sees half of another's chunks. A document the items no longer bring keeps its chunks with upsert; use replace to drop it.

The store's first insert sets its embedding model and vector size. Later inserts of another model or size fail: their vectors would not compare. With `item`, the model is the first item's `embeddingModel`, which [Embeddings](embeddings.md) sets, and every item's vector must be the same size.

The store, mode, Vectors setting and embedding settings are taken from the first item; **Text**, **Document ID** and **Metadata** are evaluated for each item. An item with no text, or more than 32,000 characters, fails the node. With no input items, the node stores nothing and gives no output.

## Input and Output

- **Inputs:** `main`, one item per chunk, such as [Text Splitter](text-splitter.md)'s.
- **Outputs:** `main`, one item: `store`, `storeId`, `mode`, `inserted` (chunks), `documents`, `archived` (chunks archived by upsert or replace), `model`, `dimensions` and, when it embedded, `usage`.

Embedding counts against the workspace's [AI usage limits](../FLOWS-AI.md#usage-limits), and a run that called the model is audited as `ai.call`.

## Example

After Text Splitter cut a runbook into 12 chunks, store `Runbooks` with the defaults gives `{"store": "Runbooks", "mode": "upsert", "inserted": 12, "documents": 1, "archived": 11, "model": "text-embedding-3-small", "dimensions": 1536, …}` when the runbook had 11 chunks before.

[Flow Nodes](README.md)
