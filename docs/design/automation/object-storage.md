# Object storage and files

> **Status:** Built (v1.19.0, the Automation stack !137 merged through !190). User docs: [Object storage](../../AUTOMATION-STORAGE.md).

Checklist: WMI-0903–0911. Reference: Windmill [large data files](https://www.windmill.dev/docs/core_concepts/persistent_storage/large_data_files), [files and binary data](https://www.windmill.dev/docs/core_concepts/files_binary_data) and [volumes](https://www.windmill.dev/docs/core_concepts/volumes), read 2026-10-21.

## Decisions

- **Storage is a resource.** A workspace's storage is one of its [connection resources](resources-and-secrets.md) (`s3`, `azure_blob`, `gcs`), not a separate credential store. Credentials, rotation, secret backends and permissions come with it.
- **As whoever chose it.** A workspace admin chooses the resource and must be able to use it. Every read and write resolves it as them, so revoking their access stops the storage, and the page says why. This mirrors Schedules running as their saver.
- **Through Core, not presigned.** Files stream through Core with the workspace role checked on each request, so the browser and runs never hold bucket credentials or presigned URLs. The cost is a 512 MiB limit per file and Core's bandwidth. Presigned direct transfer is a later option.
- **No SDKs.** `internal/objectstore` speaks SigV4 (the existing `internal/s3`), Azure Shared Key and Google's JSON API with a service-account token through `golang.org/x/oauth2/google`, which was already a dependency. One contract test runs against stand-ins for all three.
- **References are `{"s3": key}`.** This is Windmill's shape, so scripts ported from Windmill keep working with `wmi.storage`. Keys are relative and validated (no `..`, no empty parts) and live under the workspace's prefix.
- **Assets.** Writes and reads through WeManageIt record the person, the run (from the run token) and a read count in `storage_assets`. Objects written outside WeManageIt are listed without history; nothing is guessed.
- **Downloads are attachments.** They are sent as `application/octet-stream`, with `Content-Security-Policy: sandbox` and `nosniff`. The stored type goes in `X-WMI-Content-Type`, so stored HTML never runs on WeManageIt's origin.

## Interface

**Automation → Storage**:

- **Where files go**: a facts panel with the resource, kind, prefix and who chose it, and **Choose storage / Change** for workspace admins.
- **Files**: a flush table with a folder trail, folder rows and file rows (size, writer or run, reads, changed). **Upload files** is shown to operators and above, and delete to developers and above.

## Second part (WMI-0909, WMI-0910)

- **Binary inputs and outputs**: run forms upload files as `format: "file"` inputs into the workspace's storage and pass references. Results that are references, or `{"s3": …}` inside a result, render as download links.
- **Named volumes**: an Action declares `volumes: [{name, path}]`. Before a run, the volume's files (`volumes/<name>/…` in the workspace's storage) are copied into the run's directory. Afterwards, changed and new files are written back. This is for Deno and container runtimes on Core first.
