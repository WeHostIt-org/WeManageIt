# Retrieval in Flows (RAG)

Graph Flows can answer from your own documents. You load documents into a workspace **vector store** once, or on a Schedule, and then search it from any Flow of the workspace. Connected to an [AI Agent](flow-nodes/ai-agent.md)'s Tools handle, a search becomes the agent's **retriever**: the model looks up passages before it answers.

| Node | Type | What It Does |
|---|---|---|
| [Document Loader](flow-nodes/document-loader.md) | `ai.documentLoader` | Turns text, Markdown, HTML, JSON or CSV in items into documents. |
| [Text Splitter](flow-nodes/text-splitter.md) | `ai.textSplitter` | Cuts documents into overlapping chunks small enough to embed. |
| [Embeddings](flow-nodes/embeddings.md) | `ai.embeddings` | Turns text into embedding vectors with a provider's model. |
| [Vector Store Insert](flow-nodes/vector-store-insert.md) | `ai.vectorInsert` | Embeds chunks and keeps them in a vector store. |
| [Vector Store Query](flow-nodes/vector-store-query.md) | `ai.vectorQuery` | Finds the chunks most like a query; an AI Agent's retriever as a tool. |

## A Typical Pair of Flows

**Ingest** (manual, or on a Schedule): Manual Trigger → HTTP Request (fetch the runbook pages) → Document Loader (format `html`) → Text Splitter → Vector Store Insert (store `Runbooks`, mode `upsert`).

**Answer** (Chat trigger): Chat → AI Agent, with Vector Store Query (store `Runbooks`) on the agent's Tools handle. The agent sees a tool named after the node, such as `search_runbooks`, that takes a `query`, and gets back the best matches with their text, score, document ID and metadata.

Run the ingest Flow again when the documents change. With `upsert`, each document's old chunks are archived and its new ones stored, so a page that shrank leaves nothing stale behind.

## Embedding Providers

Embeddings use the same Credentials as the other AI nodes (see [AI in Flows](FLOWS-AI.md#providers)), with the key added at egress, and count against the same [usage limits](FLOWS-AI.md#usage-limits).

| Provider | Credential type | Suggested models |
|---|---|---|
| OpenAI | `ai_openai` | `text-embedding-3-small`, `text-embedding-3-large` |
| Voyage AI | `ai_voyage` | `voyage-3.5`, `voyage-3.5-lite`, `voyage-code-3` |
| Google Gemini | `ai_gemini` | `gemini-embedding-001` |
| Mistral | `ai_mistral` | `mistral-embed` |
| Ollama | `ai_ollama` | `nomic-embed-text`, `mxbai-embed-large` |
| OpenAI-compatible | `ai_openai_compatible` | whatever the endpoint serves at `/embeddings` |

Anthropic, xAI and DeepSeek serve no embedding models. With Claude as the agent's model, Voyage AI is the usual choice for embeddings. A Voyage AI Credential works only in the RAG nodes: it has no chat models.

Voyage AI and Gemini embed stored text and search queries a little differently; the nodes tell them which is which (Embeddings' **Embed as**; Insert always embeds documents and Query always queries). **Dimensions** shortens vectors for the models that can (OpenAI's `text-embedding-3` models, Voyage AI, Gemini).

## Vector Stores

A vector store belongs to a workspace, and every Flow of that workspace can insert into it and query it by name. Names are up to 100 letters, digits, spaces, dots, `_` and `-`, and are unique within the workspace, ignoring case. Vector Store Insert creates a store on its first insert unless you turn off **Create the store when it is missing**.

A store keeps to the embedding model and vector size of its first insert. Vectors of another model do not compare, so inserting or querying with another model fails with the model the store holds. To change models, fill a new store.

Each chunk keeps:

- its **text**, encrypted with Core's master key (bound to its store, so it never opens elsewhere);
- its **document ID**, for upserts;
- its **metadata**, as plain JSON, so queries can filter on it. Keep secrets out of metadata;
- its **embedding**, as a `real[]` column.

Nothing in a store is deleted. Upsert and replace archive the chunks they supersede, and archiving a store archives the store and its chunks; archived rows no longer match, but stay in the database and in its snapshots.

`GET /api/flows/ai/vector-stores?workspaceId=` lists a workspace's stores for its members: each store's model, dimensions, chunk and document counts and whether searches use a pgvector index, and whether the database has pgvector (`pgvector.available`, with `reason` when it does not). `POST /api/flows/ai/vector-stores/archive` with `{"workspaceId": …, "store": "<name or ID>"}` archives one, for the workspace's Developers and Admins; it is audited as `flow.ai.vector_store.archive`. Chunk text is never listed.

## pgvector

Vector stores live in Core's own PostgreSQL. When the database has the [pgvector](https://github.com/pgvector/pgvector) extension, searches use it.

- **Detection.** At start Core looks for the `vector` extension. When the server has pgvector installed but the extension is not created yet, Core creates it in its own schema, `wmi_ext` (as it does pg_trgm for Search), if the database user may. Core logs which it found: `Flows: created pgvector …`, or `Flows: pgvector is not available (…)` with the reason. The vector store list reports the same.
- **Indexes.** Each store gets its own HNSW index for cosine distance, on its chunks' embeddings cast to `vector` (or `halfvec` above 2,000 dimensions, up to 4,000), built on the store's first search. Stores of larger vectors are searched without an index. With pgvector 0.8 or later, filtered searches keep scanning the index until enough chunks pass the filter.
- **Without pgvector**, every store still works: a search reads the store's vectors and ranks them exactly. That suits stores up to 200,000 chunks; larger stores refuse searches until pgvector is installed.

The PostgreSQL bundled with Core (`compose.yaml`, the Swarm stack and the Kubernetes manifests) is `pgvector/pgvector:0.8.6-pg18-bookworm`, and Core moves Compose installs that still run `postgres:18-alpine` to it by itself ([Database updates](UPGRADES.md#database-updates-before-core-starts)). For a PostgreSQL you run yourself, add the extension package for your PostgreSQL version to the database server (for example `postgresql-18-pgvector` on Debian and Ubuntu; managed services such as RDS, Aurora and Cloud SQL offer it, and Azure needs `vector` in `azure.extensions`), and either let Core create the extension on its next start or run `CREATE EXTENSION vector;` as a superuser. Embeddings are stored the same way with or without it, so installing pgvector later needs no migration.

### Snapshots

[Database snapshots](BACKUPS.md) carry vector stores and their chunks like any other table: embeddings are a plain `real[]` column, so a snapshot restores into a database with or without pgvector. The stores' pgvector indexes (named `*_wmi_vec`) name the extension's schema, so snapshots leave them out, like Search's `*_wmi_trgm` indexes, and Core builds each again on the store's next search.

## Limits

- One chunk is at most 32,000 characters; split longer text first.
- Text Splitter's chunks are 50 to 32,000 characters.
- Embeddings are requested 96 texts at a time; a node run is at most 10,000 items, as for any node.
- A query returns 1 to 100 matches.
- Without pgvector, a store is searched up to 200,000 chunks.
- Document Loader reads text from item fields. Files (binary items) are not read yet.

[Flows](FLOWS.md) · [AI in Flows](FLOWS-AI.md) · [Flow Nodes](flow-nodes/README.md)
