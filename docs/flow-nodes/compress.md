# Compress

Compress puts items' files into ZIP archives, all items' files into one or one archive per item, or gzips each file on its own. Use it to send many files as one download or upload, or to make a large file smaller before storing it.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Format (`format`) | `zip` or `gzip`. | `zip` |
| Archives (`zipMode`) | With `zip`: `allItems` puts every item's files in one archive; `eachItem` makes one archive per item. | `allItems` |
| Files (`binaryProperties`) | The item's files to include, by their names under `binary`, separated by commas, such as `report, logo`. Empty includes all of them. | none |
| Archive name (`archiveName`) | With `zip`: the archive's file name. | `archive.zip` |
| Compression (`level`) | `default`, `fastest`, `smallest`, or `none` (ZIP entries are stored as they are). | `default` |
| Output binary property (`outputProperty`) | With `zip`: the name the archive gets under `binary`. | `data` |

**Files** is evaluated for the first item, and **Archive name** for each item with `eachItem` (for the first with `allItems`). The other parameters are used as written.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

| Format and Archives | Output |
|---|---|
| `zip`, `allItems` | One item, `{"fileName", "size"}`, with the archive under **Output binary property**, paired with every input item. |
| `zip`, `eachItem` | One item per input item: its JSON, with the archive under **Output binary property** as its only file. |
| `gzip` | One item per input item: the item, with each chosen file replaced by a gzipped copy of the same name under `binary`, named after the file with `.gz` added (`report.csv.gz`), of type `application/gzip`. |

ZIP entries are named after the files' names. A file without a name takes its name under `binary`, and a name the archive already has gets a number: `report.csv`, `report (2).csv`. A gzipped file records the original file's name, so [Decompress](decompress.md) gives it back.

Archives are written as they are read, without holding the files in memory.

## Examples

**One ZIP of every invoice.** After a [Read File](read-file.md) node with the pattern `invoices/2026-11/*.pdf`, Compress with **Archive name** `invoices-2026-11.zip` gives one item with every PDF in the archive under `binary.data`.

**Gzip a large export.** An item with a CSV under `binary.data`, with **Format** `gzip`, keeps its JSON and gets `export.csv.gz` under `binary.data`.

## Limits and Errors

- An archive or gzipped file is at most the limit for one file, and counts against the run's limit ([Binary Data](../FLOWS.md#binary-data)).
- A name in **Files** that an item does not have fails the node and names the item's files: *item 1 has no file "logo"; its files are data*.
- An item with no files adds nothing to an archive.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
