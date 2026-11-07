# Extract from File

Extract from File reads each item's file into items: the rows of a CSV, TSV or XLSX file, the entries of a JSON or NDJSON file, or the whole file as text or base64 in a field. Use it after [Read File](read-file.md), an upload to a [Webhook](webhook.md) or [Form](form.md), or an [HTTP Request](http-request.md) that downloaded a file.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Format (`format`) | `csv`, `tsv`, `json`, `ndjson`, `xlsx`, `text` or `base64`. | `csv` |
| Binary property (`binaryProperty`) | The item's file to read, by its name under `binary`. | `data` |
| First row is the header (`header`) | With `csv`, `tsv` and `xlsx`: the first row names the fields. Off, fields are `column_1`, `column_2` and so on. | on |
| Delimiter (`delimiter`) | With `csv`: the character between values. | `,` |
| Sheet (`sheet`) | With `xlsx`: the sheet to read. Empty reads the first sheet. | none |
| Range (`range`) | With `xlsx`: the cells to read, such as `A1:D200`. Empty reads the whole sheet. | none |
| Field (`destinationField`) | With `text` and `base64`: the field to put the file's contents in. | `data` |

**Delimiter**, **Sheet** and **Range** are evaluated for each item. The other parameters are used as written.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`. Every output item pairs with the input item whose file it came from.

| Format | Output |
|---|---|
| `csv`, `tsv`, `xlsx` | One item per row. A header cell that is empty names its field `column_<n>`; a row shorter than the header gets `null` for the fields it lacks. Empty rows are skipped. |
| `json` | One item per entry of a list, or one item for any other value. Entries that are not objects become `{"data": entry}`. |
| `ndjson` | One item per line, as for `json`; empty lines are skipped. |
| `text` | The input item, its JSON and files kept, with the file's text in **Field**. |
| `base64` | The input item, its JSON and files kept, with the file's contents as base64 in **Field**. |

Rows and entries are new items: they do not carry the input item's fields or files.

- **CSV and TSV** values are text. Quotes may be loose, rows may have different lengths, and a UTF-8 byte order mark is ignored.
- **XLSX** cells give numbers, booleans and text. A formula gives the value the workbook saved with it, and an error cell its text, such as `#DIV/0!`. Dates are the spreadsheet's serial numbers, such as `45600`. With **Range**, the range's first row is the header.
- **Text** that is not valid UTF-8 has the invalid bytes replaced with `�`.

## Examples

A CSV file:

```text
name,team
Ana,ops
Bo,
```

gives:

```json
[{"name": "Ana", "team": "ops"}, {"name": "Bo", "team": ""}]
```

With **First row is the header** off, it gives three items, the first `{"column_1": "name", "column_2": "team"}`.

An NDJSON file:

```text
{"id": 1}
{"id": 2}
```

gives `[{"id": 1}, {"id": 2}]`.

## Limits and Errors

- A file is read into memory, at most 64 MiB; a larger one fails the node. So does an XLSX workbook whose parts expand to more than 64 MiB.
- At most 10,000 rows or entries in all; more fail the node.
- An item without the file fails the node and names the item's files: *item 0 has no file "data"; its files are upload*.
- A file that does not read as its format fails the node, with the file's name: *item 0: orders.csv is not valid CSV: …*, *item 0: line 3 of events.ndjson is not valid JSON*.
- With `xlsx`, a missing sheet fails the node and lists the workbook's sheets. **Range** is one cell, or two such as `A1:D20` with the second below and right of the first; `$` signs are ignored. Anything else fails: *give a range such as A1:D20*.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
