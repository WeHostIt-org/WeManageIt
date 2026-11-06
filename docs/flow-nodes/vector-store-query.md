# Vector Store Query

Vector Store Query finds the chunks of one of the workspace's vector stores most like a query, by the cosine similarity of their embeddings. Connected to an [AI Agent](ai-agent.md)'s Tools handle, it is the agent's **retriever**: the model asks it for passages before it answers.

Vector stores, pgvector, providers and limits are described in [Retrieval in Flows](../FLOWS-RAG.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Vector store (`store`) | Required. The store's name (or ID), in this workspace. A store the workspace lacks fails the node; Query never creates one. | none |
| Query (`query`) | What to look for. As an agent's tool, empty means the model's query. | `{{ $json.chatInput }}` |
| Matches (`topK`) | At most this many chunks, best first, 1 to 100. | 4 |
| Minimum score (`minScore`) | Leave out matches whose cosine similarity is less than this, from -1 to 1. | empty (keep all) |
| Metadata filter (`filter`) | An object: only chunks whose metadata contains these values, such as `{"source": "handbook"}`. An array in the metadata matches when it contains the values given, or the single value given. Values compare by type: `2` does not match `"2"`. | none |
| Output (`output`) | `matches` gives an item per chunk; `combined` one item per query. | `matches` |
| Embedding Credential (`credential`) | Required. The Credential of the model the store was filled with. | none |
| Embedding model (`model`) | Required. The store's model. | `text-embedding-3-small` |
| Dimensions (`dimensions`) | The size the store was filled with, when it was shortened. | empty |

The query must be embedded with the store's own model, so querying with another fails and names the store's model; so does a query vector of another size than the store's. An item with an empty query fails the node. A store that was never filled gives no matches.

How the search runs (a pgvector index, or exact search without pgvector) is described in [pgvector](../FLOWS-RAG.md#pgvector). Embedding the query counts against the workspace's [AI usage limits](../FLOWS-AI.md#usage-limits), and a run that called the model is audited as `ai.call`.

## Input and Output

- **Inputs:** `main`, one query per item.
- **Outputs:** `main`. With `matches`, an item per chunk: `content`, `score`, `documentId`, `metadata`, `chunkId`, `rank`, `query` and `store`. With `combined`, an item per query: `query`, `store`, `matches` (each with `content`, `score`, `documentId`, `metadata` and `chunkId`, best first), `text`, the matches' text joined with `---` lines, and, when nothing matched, `note`.

## As an AI Agent's Retriever

Connect the node to an AI Agent's Tools handle. Unless its tool settings say otherwise, it offers the model a tool named after the node (such as `search_runbooks`) with one required input, `query`, and the description *Searches Runbooks for passages relevant to a query…* (the node's **Notes**, when set, replace that description). The tool always answers `combined`, so the model gets the passages with their sources and scores. Leave **Query** empty or at its default to search with the model's query; set it to an expression that uses `$tool.input.query` to change it, such as `{{ 'ops: ' + $tool.input.query }}`.

Give the agent's system prompt a line such as *Answer from the runbooks; cite the document ID of each passage you use.*

## Example

Store `Handbook`, Matches `2` and the query `what do restores need?` give two items, the first such as `{"content": "Restores need the vault master key.", "score": 0.82, "documentId": "handbook", "metadata": {"source": "handbook", "chunk": 2, "chunks": 3}, "rank": 1, …}`.

[Flow Nodes](README.md)
