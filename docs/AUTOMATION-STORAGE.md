# Workspace storage

Each [automation workspace](WORKSPACES.md) can keep large files in object storage: reports, exports, images, datasets. Runs write them and pass them on to other steps, Flows and apps as **file references**, and people browse, upload and download them under **Automation → Storage**.

## Choosing the storage

A workspace admin picks one of the workspace's [connection resources](AUTOMATION-RESOURCES.md) under **Storage → Choose Storage**:

| Resource type | Store |
|---|---|
| `s3` | Amazon S3, or an S3-compatible store such as Cloudflare R2 or MinIO (set the endpoint, and path-style addresses for MinIO) |
| `azure_blob` | A container in an Azure storage account, with the account key (Shared Key) |
| `gcs` | A Google Cloud Storage bucket, with a service account key |

- An optional **prefix** puts the workspace's files in a folder of the bucket, so several workspaces can share one bucket.
- Reads and writes use the resource as the admin who chose it, and their access is checked each time. When they lose access to the resource, the page says why the storage cannot be used.
- The bucket's credentials stay on Core. Files are streamed through it, up to 512 MiB each.
- Removing the storage leaves the files in the bucket.

## Who can do what

| | Viewers | Operators | Developers | Workspace admins |
|---|---|---|---|---|
| Browse and download files | Yes | Yes | Yes | Yes |
| Upload files, and runs that write them | No | Yes | Yes | Yes |
| Delete files | No | No | Yes | Yes |
| Choose the storage | No | No | No | Yes |

Downloads are always served as attachments, with `Content-Security-Policy: sandbox`, so a stored HTML or SVG file never runs with WeManageIt's origin. The stored type is in `X-WMI-Content-Type`.

## File references

A file is referenced as `{ "s3": "<key>" }`, the same shape as Windmill's S3 objects. Keys are relative paths without `..` or empty parts.

In TypeScript Actions on Deno:

```ts
export async function main(input: { s3: string }) {
  const csv = await wmi.storage.readText(input);          // or wmi.storage.read(input) for bytes
  const out = await wmi.storage.write("exports/summary.json", JSON.stringify({ rows: csv.split("\n").length }), "application/json");
  return out;                                               // { s3: "exports/summary.json", size, contentType }
}
```

`wmi.storage.list(prefix)` lists files. Other runtimes use the API with the run's token and `WMI_WORKSPACE_ID`:

```sh
curl -fsS -X PUT -H "Authorization: Bearer $WMI_TOKEN" -H "X-WMI-Request: 1" -H "Content-Type: text/csv" \
  --data-binary @report.csv "$WMI_API_URL/api/workspaces/$WMI_WORKSPACE_ID/storage/file?key=reports/report.csv"
```

A step that returns a reference hands it to the next step of a [Flow](FLOWS.md) like any other result, and app backends, which are Actions, read and write files the same way.

## Files as inputs and results

- **Inputs**: an Action input of type `object` with the format `file` (**Shown as → File** in the inputs editor) is a file picker in run forms. The file is uploaded into the workspace's storage under `uploads/`, and the run receives its reference. Runs started through the API pass `{"s3": key}`; any other value is refused before the run is queued.
- **Results**: a result that is a file reference (`{s3, size, contentType}`) shows as a download link in the run's results.

SQL scripts write large results to files and read files as inputs: see [SQL](ACTIONS.md#results-and-inputs-as-files). [DuckDB](DUCKDB.md) scripts read and write files, Parquet included, as `'storage://path'`.

## Named volumes

A volume is a named folder that persists between runs of TypeScript (Deno) Actions on Core: caches, state files, models.

- Under **Settings → Where It Runs → Volumes**, give `name:folder` pairs, such as `cache:cache, state:state` (up to four).
- Before each run, the volume's files (`volumes/<name>/` in the workspace's storage) are copied into the folder of the run's directory.
- After a **successful** run, new and changed files are written back, and files the run deleted are removed. A failed run saves nothing, so a crash cannot leave a half-written state.
- Each volume holds at most 1 GiB and 10,000 files. Only regular files are kept, not links.
- Runs that mount volumes need workspace storage, and a user who may write files (operators and above).
- The run's output says how many files were restored and saved.

Volumes are not available for runs on workers. Container runtimes keep folders through the [Agent Library](AGENT-LIBRARY.md#volumes).

## Files as assets

Core records each file's history when it is written or read through WeManageIt:

- who wrote it last, and whether it was a run (with the execution);
- how many times it was read, and by which run last.

**Storage** shows these beside each file, together with its size and type. Files that are written to the bucket directly, outside WeManageIt, appear with their size and date but no history.

## API

| Route | Does |
|---|---|
| `GET/PUT/DELETE /api/workspaces/{id}/storage` | The workspace's storage resource and prefix. |
| `GET /api/workspaces/{id}/storage/objects?prefix=&page=&limit=` | Files in key order, with their history. |
| `GET/PUT/DELETE /api/workspaces/{id}/storage/file?key=` | Download, upload (the body is the file) and delete. |

## Not included yet

- Volumes for container runtimes and workers.
- Files larger than 512 MiB, multipart uploads, and presigned links that let a browser talk to the bucket directly.
- Azure SAS tokens, Entra ID or managed identities for Blob Storage, and Google workload identity.

## Verification

- `internal/objectstore` tests run the same contract (put, get with metadata, missing objects, paged listings by prefix, deleting twice) against stand-in S3, Azure Blob and Google Cloud Storage servers (`internal/objectstore/fakestore`), checking each request's credentials.
- `internal/server` `TestWorkspaceStorage` covers:
  - choosing the storage: workspace admins only, prefixes without `..`;
  - roles for uploading, downloading and deleting;
  - keys kept inside the prefix, and downloads served as attachments;
  - a Deno run reading a file reference and writing a new file;
  - each file's writer, run and read count;
  - the same through Azure Blob Storage and Google Cloud Storage;
  - file inputs: refused on non-object inputs and when a run passes something other than a reference;
  - a named volume counting across runs, unchanged by a failed run, and stored in the bucket.
- `web/tests/storage.mjs` drives the real server with a stand-in bucket. It chooses the storage, uploads, browses folders, downloads and deletes. It runs an Action whose file input is uploaded from the run form and whose file result shows as a download link, and checks the phone layout.
- `internal/server` `TestSQLFiles` writes SQL results to files and reads them as inputs.

## Desktop app

The desktop app shows Storage as the web does: choosing the workspace's storage resource and prefix, uploading, downloading, folders and Show More are native, with files passing through Core. Deleting a file opens the browser.
