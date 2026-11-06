# Document Loader

Document Loader turns the content of each item into documents for [Text Splitter](text-splitter.md) and the vector stores: plain text as it is, the readable text of an HTML page, indented JSON, or a document per row of a CSV.

Vector stores, providers and limits are described in [Retrieval in Flows](../FLOWS-RAG.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Content (`text`) | Required. The document's content, such as an HTTP Request's body. | `{{ $json.text }}` |
| Format (`format`) | `auto`, `text`, `markdown`, `html`, `json` or `csv`. `auto` guesses from the content. | `auto` |
| Document ID (`documentId`) | Names the document, so inserting it again replaces it (Vector Store Insert's `upsert`). Empty is a digest of its content. | empty |
| Metadata (`metadata`) | Name and value pairs kept with each chunk and returned with matches; Vector Store Query can filter on them. Stored unencrypted, so keep secrets out. | none |

HTML loses its scripts, styles and markup; block elements become line breaks, and the page's title goes in the metadata as `title`. CSV makes a document of each row, as `column: value` lines under the header's names; with a document ID, rows are numbered `id#1`, `id#2` and so on.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, an item per document: `pageContent` (the text), `documentId`, and `metadata` (yours, with `format`, and `row` for CSV rows).

Empty documents are left out.

## Example

After an HTTP Request that fetched a wiki page, Content `{{ $json.body }}`, Format `html`, Document ID `{{ $json.url }}` and the metadata `source` = `wiki` give an item such as `{"pageContent": "Restore\n\nStop the app…", "documentId": "https://wiki.example/restore", "metadata": {"source": "wiki", "title": "Runbook", "format": "html"}}`.

[Flow Nodes](README.md)
