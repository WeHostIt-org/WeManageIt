# Convert to File

Convert to File turns items into a file: a CSV, TSV, JSON, NDJSON or XLSX file of all the items, or a file per item from its JSON, or from text or base64 in one of its fields. Use it before [Write File](write-file.md), an [HTTP Request](http-request.md) upload, or a [Respond to Webhook](respond-to-webhook.md) download.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Format (`format`) | `csv`, `tsv`, `json`, `ndjson`, `xlsx`, `text` or `base64`. | `csv` |
| Items (`jsonMode`) | With `json`: `allItems` writes one file with every item; `eachItem` writes one file per item. | `allItems` |
| Columns (`fields`) | With `csv`, `tsv` and `xlsx`: the fields to include, in order, such as `name` or `address.city`. Empty includes every top-level field. | none |
| Header row (`header`) | With `csv`, `tsv` and `xlsx`: write the column names as the first row. | on |
| Delimiter (`delimiter`) | With `csv`: the character between values. | `,` |
| Sheet name (`sheetName`) | With `xlsx`: the sheet's name. | `Sheet1` |
| Field (`sourceField`) | With `text` and `base64`: the field holding the text, or the base64. | `data` |
| File name (`fileName`) | The file's name. Empty is `file.` and the format's extension (`txt` for `text`, `bin` for `base64`). | none |
| MIME type (`mimeType`) | The file's type. Empty is the format's type, such as `text/csv`; `application/octet-stream` for `base64`. | none |
| Binary property (`binaryProperty`) | The name the file gets under `binary`. | `data` |

**File name** and **MIME type** are evaluated for each item when the node writes a file per item, and for the first item otherwise, like **Columns**, **Delimiter** and **Sheet name**. The other parameters are used as written.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

| Format | Output |
|---|---|
| `csv`, `tsv`, `xlsx`, `ndjson`, and `json` with `allItems` | One item, `{"fileName", "size"}`, with the file under **Binary property**, paired with every input item. |
| `json` with `eachItem`, `text`, `base64` | One item per input item: the item, its JSON and files kept, with the new file added under **Binary property** (replacing a file of that name). |

How each format writes:

- **csv** and **tsv:** a row per item. Without **Columns**, the columns are every top-level field, in the order they first appear (each item's new fields in alphabetical order). Missing values and `null` are empty; objects and lists are written as JSON.
- **xlsx:** one sheet, a row per item, with numbers and booleans as spreadsheet numbers and booleans, and everything else as text (objects and lists as JSON). No styles or formulas.
- **json:** `allItems` writes a list of the items' JSON; `eachItem` writes each item's JSON. Both are indented by two spaces.
- **ndjson:** one line of JSON per item.
- **text:** the field's value as the file, as UTF-8 text; objects and lists as JSON.
- **base64:** the field's base64 decoded into the file. Padded and unpadded base64 both work, and so does a `data:` URL such as `data:image/png;base64,iVBOR…`.

## Examples

Items:

```json
[{"name": "Ana", "team": {"id": 7}}, {"name": "Bo", "age": 31}]
```

`csv` with no **Columns** writes `file.csv`:

```text
name,team,age
Ana,"{""id"":7}",
Bo,,31
```

`csv` with **Columns** `name` and `team.id`:

```text
name,team.id
Ana,7
Bo,
```

**An image from an API's JSON.** An item `{"logo": "iVBORw0KGgo…"}` with **Format** `base64`, **Field** `logo`, **File name** `logo.png` and **MIME type** `image/png` gets the decoded image under `binary.data`.

## Limits and Errors

- The file is at most the limit for one file, 256 MiB unless an instance administrator changed it, and counts against the run's limit ([Binary Data](../FLOWS.md#binary-data)).
- A CSV or TSV file is built in memory, at most 64 MiB.
- An XLSX cell holds at most 32,767 characters, and a sheet name is up to 31 characters, without `[ ] : * ? / \`.
- **Delimiter** is one character.
- With `text` and `base64`, an item without **Field** fails the node: *item 0 has no field "data"*. A value that is not base64 fails it too: *item 0: data is not base64*.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
