# Document Loader

Document Loader turns the content of each item into documents for [Text Splitter](text-splitter.md) and the vector stores: plain text and Markdown as they are, the readable text of an HTML page, indented JSON, or a document per row of a CSV.

Vector stores, providers and limits are described in [Retrieval in Flows](../FLOWS-RAG.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Content (`text`) | Required. The document's content, such as an HTTP Request's body or a file's text. | `{{ $json.text }}` |
| Format (`format`) | `auto`, `text`, `markdown`, `html`, `json` or `csv`. | `auto` |
| Document ID (`documentId`) | Names the document, so inserting it again replaces it (Vector Store Insert's `upsert`). Empty is a digest of its content. | empty |
| Metadata (`metadata`) | Name and value pairs kept with each chunk and returned with matches; Vector Store Query can filter on them. Stored unencrypted, so keep secrets out. | none |

`auto` reads valid JSON that starts with `{` or `[` as `json`, a page that starts with `<!doctype html` or `<html` as `html`, text with a Markdown heading line (such as `# Title`) as `markdown`, and anything else as `text`. It never guesses `csv`; choose it.

- **text** and **markdown** are kept as they are. Text Splitter's `markdown` method splits at the headings.
- **html** loses its scripts, styles and markup; block elements become line breaks, and the page's title goes in the metadata as `title` unless your metadata has one.
- **json** is indented, so it splits at its lines.
- **csv** makes a document of each row, as `column: value` lines under the header's names (`column 3` where a header cell is empty); empty values and empty rows are left out. With a document ID and several rows, rows are numbered `id#1`, `id#2` and so on; without one, each row's ID is a digest of its text. A CSV that does not parse fails the node.

## Files

Document Loader reads text from item fields, not files. For a file (a Form or Webhook upload, [Read File](read-file.md), or an HTTP Request that downloaded one), put [Extract from File](extract-from-file.md) with format `text` before it, and set Content to the field it fills: `{{ $json.data }}` by default. PDF and Word documents are not read.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, an item per document: `pageContent` (the text), `documentId`, and `metadata` (yours, with `format`, and `row` for CSV rows when there are several).

Empty documents are left out.

## Example

After an HTTP Request that fetched a wiki page (a text response is the item `{"data": "<html>…"}`), Content `{{ $json.data }}`, Format `html`, Document ID `https://wiki.example/restore` and the metadata `source` = `wiki` give an item such as `{"pageContent": "Restore\n\nStop the app…", "documentId": "https://wiki.example/restore", "metadata": {"source": "wiki", "title": "Runbook", "format": "html"}}`.

[Flow Nodes](README.md)
