# Text Splitter

Text Splitter cuts each document into chunks small enough to embed. Chunks overlap, so a passage cut in two still reads whole in one of them.

Vector stores, providers and limits are described in [Retrieval in Flows](../FLOWS-RAG.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Text (`text`) | Required. The text to split. | `{{ $json.pageContent }}` |
| Split by (`method`) | `recursive`, `character` or `markdown`. | `recursive` |
| Separator (`separator`) | With `character`: where to cut. | a blank line |
| Chunk size (`chunkSize`) | At most this many characters per chunk, 50 to 32,000. | 1,000 |
| Overlap (`chunkOverlap`) | Characters of each chunk's end that start the next; less than the chunk size. | 200 |

- **recursive** cuts at blank lines first; pieces still too long are cut at line breaks, then sentences, then words, and as a last resort anywhere. Pieces are then joined into chunks up to the size.
- **character** cuts only at the separator, and anywhere in a piece longer than a chunk.
- **markdown** cuts at headings first (not inside fenced code), then splits each section recursively. Each chunk's metadata has `headings`, its heading path, such as `Guide > Install`.

## Input and Output

- **Inputs:** `main`, documents such as [Document Loader](document-loader.md)'s.
- **Outputs:** `main`, an item per chunk: `pageContent`, `documentId` (the document's, or a digest of its text) and `metadata` (the document's, with `chunk` and `chunks`, its number and the document's count).

A run gives at most 10,000 chunks; split fewer documents per run, or make the chunks larger.

## Example

A 3,000-character document split with the defaults gives four chunks of up to 1,000 characters, each starting with up to 200 characters of the one before.

[Flow Nodes](README.md)
