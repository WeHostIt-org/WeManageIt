# Embeddings

Embeddings turns each item's text into an embedding vector, a list of numbers that places texts of similar meaning near each other. [Vector Store Insert](vector-store-insert.md) and [Vector Store Query](vector-store-query.md) embed on their own; use this node when you want the vectors in the items, for example to compare items with each other or to send them elsewhere.

Providers, models and limits are described in [Retrieval in Flows](../FLOWS-RAG.md#embedding-providers).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Embedding Credential (`credential`) | Required. An OpenAI, Voyage AI, Gemini, Mistral, Ollama or OpenAI-compatible Credential. | none |
| Embedding model (`model`) | Required. The provider's embedding model. | `text-embedding-3-small` |
| Dimensions (`dimensions`) | For models that can shorten their vectors, 1 to 16,000. Empty is the model's own size. | empty |
| Text (`text`) | Required. The text to embed, at most 32,000 characters. | `{{ $json.pageContent }}` |
| Embed as (`purpose`) | `document` for text to store, `query` for text to search with. | `document` |
| Put the vector in (`field`) | The field that gets the vector, without dots or spaces. | `embedding` |

**Text** is evaluated for each item; the Credential, model, **Dimensions**, **Embed as** and the field are taken from the first item.

## Input and Output

- **Inputs:** `main`. Items are embedded 96 at a time.
- **Outputs:** `main`, each input item, its files kept, with its vector in the field and `embeddingModel`, the model's name.

An item with no text, or more than 32,000 characters, fails the node (split long text with [Text Splitter](text-splitter.md) first), and so does a model that returns another size than **Dimensions** asks for. Every request counts against the workspace's [AI usage limits](../FLOWS-AI.md#usage-limits), and each run that called the model is audited as `ai.call`. Rate limits and provider outages are retried, three tries in all.

## Example

With an OpenAI Credential and the defaults, the item `{"pageContent": "Backups run nightly."}` becomes `{"pageContent": "Backups run nightly.", "embedding": [0.012, -0.034, …], "embeddingModel": "text-embedding-3-small"}`, with 1,536 numbers.

[Flow Nodes](README.md)
