# Write File

Write File writes each item's file to the workspace's [Storage](../AUTOMATION-STORAGE.md), and adds a file reference to the item that Actions and later nodes can take. Use it to keep a report a Flow made, or to hand a file to an Action.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Key (`key`) | Required. Where to write the file, such as `reports/{{ $json.name }}.csv`. A file reference (`{"s3": "<key>"}`) works too. | none |
| Binary property (`binaryProperty`) | The item's file to write, by its name under `binary`. | `data` |
| If the file exists (`ifExists`) | `overwrite`: replace it. `fail`: fail the node. | `overwrite` |

**Key** is evaluated for each input item. **Binary property** is used as written.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item for each input item, paired with it.

Each output item is its input item, files included, with the field `file` added:

```json
{"name": "november", "file": {"s3": "reports/november.csv", "size": 18432, "contentType": "text/csv"}}
```

`file` is a file reference, so a Run Action node can pass `{{ $json.file }}` to an Action input of the format `file`, and [Read File](read-file.md) can read it back. The file is written with the type the item's file has.

The node writes as the run's user, who needs to be an operator, developer or workspace admin of the workspace. Each write is recorded in the file's history on the **Storage** page, with the user and the run.

## Examples

**Keep a CSV.** A [Convert to File](convert-to-file.md) node makes `binary.data` from the items; Write File with **Key** `exports/orders-{{ $now.toFormat("yyyy-MM-dd") }}.csv` stores it.

**Write each upload.** After a [Form](form.md) node with a file field `attachment`, Write File with **Binary property** `attachment` and **Key** `requests/{{ $json.name }}/{{ $json.attachment.fileName }}` keeps the uploaded file.

## Limits and Errors

- A file written to Storage is at most 512 MiB.
- An item without the file fails the node and names the item's files: *item 0 has no file "data"; its files are report*.
- With `fail`, a key that exists fails the node: *item 0: reports/november.csv exists already*.
- Keys are relative paths of up to 1,024 bytes, without empty, `.` or `..` parts.
- A run by a viewer fails: *Write File needs a run by an operator, developer or workspace admin*. The node also fails when the workspace has no Storage, or when the run's user is no longer active or a member of the workspace.
- Items are written one at a time, in order; when one fails, the files written before it stay.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
