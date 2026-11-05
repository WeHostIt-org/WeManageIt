# Decompress

Decompress unpacks an item's ZIP, gzip, tar or tar.gz archive: one item per file in it, or every file on one item. Use it after an upload or a download that arrives as an archive, then [Extract from File](extract-from-file.md) to read the files.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Binary property (`binaryProperty`) | The item's archive, by its name under `binary`. With `eachFile`, also the name each unpacked file gets. | `data` |
| Output (`output`) | `eachFile`: one item per file. `oneItem`: one item per archive, with every file on it. | `eachFile` |
| File name prefix (`outputPrefix`) | With `oneItem`: the files go under `binary` as the prefix and a number, from 0. | `file_` |

**File name prefix** is evaluated for each item. The other parameters are used as written.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`. Every output item pairs with the input item whose archive it came from.

| Output | Items |
|---|---|
| `eachFile` | One item per file: `{"path", "fileName", "size"}`, with the file under **Binary property**. `path` is the file's path in the archive, such as `reports/2026/a.csv`, and `fileName` its last part. |
| `oneItem` | One item per archive: the input item's JSON, with `files`, the list of paths in the archive, and the files under `binary` as `file_0`, `file_1` and so on, in the same order. The archive itself is not kept on the item. |

The kind of archive comes from the file's first bytes, and its name or type:

- **ZIP:** every file in it.
- **gzip:** one file, named as the gzip file records, or as the archive without `.gz`.
- **tar:** every file in it.
- **tar.gz:** a gzip file named `.tgz` or `.tar.gz`, or of type `application/x-gtar`, is read as tar. A gzipped tar file with another name gives one file, the tar; a second Decompress unpacks it.

Each file's type comes from its extension, or else from its first bytes. Folders are left out. Links, devices, absolute paths and paths that leave the archive (`../`) are skipped, and the node's log says how many.

## Examples

A ZIP with `orders.csv` and `img/logo.png`, with `eachFile`:

```json
[
  {"path": "orders.csv", "fileName": "orders.csv", "size": 2048},
  {"path": "img/logo.png", "fileName": "logo.png", "size": 5120}
]
```

each with its file under `binary.data`. With `oneItem`, one item gets `"files": ["orders.csv", "img/logo.png"]`, with `binary.file_0` and `binary.file_1`.

## Limits and Errors

- At most 10,000 entries in an archive, and 10,000 output items in all.
- An archive may expand to at most 200 times its own size (at least 1 MiB). Past that, it is refused as a likely archive bomb.
- Each unpacked file counts against the limits for one file and for one run ([Binary Data](../FLOWS.md#binary-data)).
- A file that is not an archive fails the node: *item 0: notes.txt: it is not a ZIP, gzip, tar or tar.gz archive*. So does a damaged one: *it is not a valid ZIP archive*.
- An item without the archive fails the node and names the item's files.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
