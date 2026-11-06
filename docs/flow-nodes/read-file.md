# Read File

Read File reads files from the workspace's [Storage](../AUTOMATION-STORAGE.md) into items, one item per file. Give it a key, a pattern such as `reports/*.csv`, or a file reference an Action returned. Use it to bring a stored file into a Flow, then [Extract from File](extract-from-file.md) to read its rows.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Key or pattern (`key`) | Required. A key in the workspace's Storage, such as `reports/2026-11.csv`, or a pattern: `*` and `?` match within one folder, and `[abc]` matches one of the characters. A file reference (`{"s3": "<key>"}`), such as `{{ $json.file }}`, works too. | none |
| Binary property (`binaryProperty`) | The name each file gets under the item's `binary`. | `data` |

**Key or pattern** is evaluated for each input item. **Binary property** is used as written.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item for each file read, paired with the input item whose key matched it.

Each item is:

```json
{"key": "reports/2026-11.csv", "size": 18432, "contentType": "text/csv", "modified": "2026-11-04T09:15:00Z"}
```

with the file under `binary.data` (or **Binary property**). `modified` is left out when the Storage does not report it.

The file's type is the one the Storage holds. When it holds none, or `application/octet-stream`, the type comes from the key's extension, or else from the file's first bytes.

A pattern that matches no files gives no items, without an error. A pattern matches keys in the folder its fixed part names: `reports/*.csv` matches `reports/a.csv` but not `reports/2026/a.csv`.

The node reads as the run's user, who needs to be a member of the workspace (viewers and above). Each read is recorded in the file's history on the **Storage** page, with the run.

## Examples

**One file.** **Key or pattern** `exports/orders.json` gives one item with the file under `binary.data`. An [Extract from File](extract-from-file.md) node with **Format** `json` turns it into one item per order.

**A folder.** **Key or pattern** `invoices/2026-11/*.pdf` gives one item per PDF in that folder. A [Compress](compress.md) node after it puts them all in one ZIP.

**A file an Action wrote.** After a Run Action node whose result is `{"s3": "exports/summary.csv", "size": 210, "contentType": "text/csv"}`, **Key or pattern** `{{ $json }}` reads that file.

## Limits and Errors

- At most 1,000 files in one node run; a pattern that matches more fails the node: *the pattern matches over 1000 files; read fewer at a time*.
- A pattern lists at most 10,000 keys under its folder, subfolders included; matches beyond them are not read.
- Each file counts against the limits for one file and for one run ([Binary Data](../FLOWS.md#binary-data)).
- A key that is not in the Storage fails the node: *item 0: could not read reports/x.csv: no such file in the workspace's storage*.
- Keys are relative paths of up to 1,024 bytes, without empty, `.` or `..` parts.
- The node fails when the workspace has no Storage, or when the run's user is no longer active or a member of the workspace.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
