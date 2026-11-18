# File Transfer

File Transfer copies, moves or syncs files between [File Sharing](../FILE-SHARING.md) shares and [File Connections](../FILE-SHARING.md#file-connections) (SFTP, FTPS and WebDAV servers). It is the node behind **File Sharing → Transfer Jobs**, and you can use it in any Flow.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Source kind (`sourceKind`) | `share` or `connection`. | `connection` |
| Source (`sourceId`) | Required. The share's or File Connection's ID. | none |
| Source folder (`sourcePath`) | The folder to transfer from. `..` cannot leave the share or the connection's base folder. | `/` |
| Target kind (`targetKind`), Target (`targetId`), Target folder (`targetPath`) | The same, for where files go. The target folder must exist. | `share`, none, `/` |
| Mode (`mode`) | `copy` leaves the source as it is; `move` removes each source file after its copy is verified; `sync` makes the target match the source. | `copy` |
| Include (`include`), Exclude (`exclude`) | Patterns, separated by commas. A pattern without `/` matches file names in every folder (`*.csv`); one with `/` matches the path from the source folder (`reports/*.pdf`). Empty Include takes every file. | empty |
| Only files newer than (`newerThanDays`) | Only files modified within so many days; `0` takes any age. | `0` |
| Only files larger than (`largerThan`) | Only files of more than so many bytes. | `0` |
| When a file exists (`overwrite`) | `ifNewer` replaces it when the source file was modified later; `never`; `always`. | `ifNewer` |
| Verify (`verify`) | `sha256` reads the copy back and compares checksums; `size` compares sizes. A target the run's user may not read is checked by size. | `sha256` |
| Mirror deletions (`mirrorDeletions`) | Sync only. Files in the target that are gone from the source (and that the patterns select) are moved to `.wmi-trash/<date>/` in the target folder, never removed. | off |
| Dry run (`dryRun`) | Lists what would be transferred without changing anything. | off |

## Input and Output

- **Inputs:** `main`. The node runs once, whatever arrives.
- **Outputs:** `main`: one item with what the run did:

```json
{"dryRun": false, "copied": 42, "bytes": 318000000, "skipped": 116, "moved": 0, "trashed": 0, "failed": 0, "failures": [],
 "actions": [{"path": "/2026-11/orders.csv", "action": "copy", "bytes": 18432}]}
```

`actions` lists the first 1000 files acted on; `action` is `copy`, `replace`, `move` or `trash`. When any file fails, the others are still transferred and the node then fails, naming the first failure, so the run shows as failed and an On Failure path runs.

## Who It Runs As

The node runs as the run's user (a Transfer Job's owner for its scheduled runs):

- a **share** end uses their own grants with protocol *job*: Read for a source (and Read And Write to **move** out of it), Upload Only or more for a target (Read And Write to replace or trash files). The share's quota, maximum file size and hidden-file rule apply, and every file appears in the share's **Activity** with the run.
- a **File Connection** end needs File sharing management and use of the connection's Credential.

Each run is audited as `fileshare.transfer.run` with its counts. Folders and files are walked on Core, with at most 200,000 files per run; symbolic links are not followed. Files are written under a temporary name and renamed once complete, so a target never shows a half-written file. An interrupted file starts again from the beginning on the next run.

## Examples

**Pull every night.** Source kind `connection` (a partner's SFTP server), Source folder `/outbound`, Target kind `share`, Target folder `/northwind`, Include `*.csv`. A Schedule node daily at 06:00 before it.

**Archive and clear.** Mode `move` from a share's `/done` folder to a WebDAV File Connection's `/archive`, Verify `sha256`: each file is removed from the share only after its copy checks out.
