# Object Storage

Object Storage works with objects in an S3 bucket: it lists, reads, writes, copies and deletes them, and makes presigned URLs. It works with Amazon S3 and S3-compatible stores such as MinIO, Backblaze B2, Wasabi, OVH and Cloudflare R2.

The bucket is either:

- an `s3` Connection Resource of the workspace, picked in the node's **S3 bucket** slot (see [Connection Resources](../AUTOMATION-RESOURCES.md)); or
- an S3 backup repository, for people who may use backup repositories.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Bucket from (`source`) | `credential` (an `s3` Connection Resource) or `repository` (an S3 backup repository). | `credential` |
| S3 bucket (slot `credential`) | With `credential`: the `s3` resource. | none |
| Backup repository (`repository`) | With `repository`: the repository's ID or name. The Builder lists the enabled S3 repositories you may use. Objects under its backup prefix are read-only. | none |
| Operation (`operation`) | `listObjects`, `getObject`, `putObject`, `copyObject`, `deleteObject` or `presignUrl`. | `listObjects` |
| Prefix (`prefix`) | With `listObjects`: only keys that start with it. | none |
| Delimiter (`delimiter`) | With `listObjects`: groups the keys below the next delimiter, such as `/`, into prefix items. | none |
| Return all (`returnAll`) | With `listObjects`: page through every object, up to 10,000. | off |
| Limit (`limit`) | With `listObjects` without **Return all**: the most items. | `100` |
| Source key (`sourceKey`) | With `copyObject`: the object to copy, in the same bucket. | none |
| Key (`key`) | The object's key, such as `reports/today.csv`; for `copyObject`, the copy's key. | none |
| Read as (`format`) | With `getObject`: `text` (UTF-8) or `base64`. | `text` |
| Content (`content`) | With `putObject`: what to write. | none |
| Content is (`encoding`) | With `putObject`: `text` or `base64`. | `text` |
| Content type (`contentType`) | With `putObject`. Empty is `text/plain; charset=utf-8` for text and `application/octet-stream` for base64. | none |
| Allow (`method`) | With `presignUrl`: `GET` (downloading) or `PUT` (uploading). | `GET` |
| Expires after (seconds) (`expiry`) | With `presignUrl`: 1 to 604,800 (7 days). | `3600` |
| Timeout (seconds) (`timeout`) | For each request to the store, 1 to 300. | `60` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

The node does its operation once for each input item, with that item's parameters.

| Operation | Items |
|---|---|
| List Objects | `{key, size, lastModified, etag}` for each object, and `{prefix}` for each group a **Delimiter** made. |
| Get Object | `{key, size, contentType, lastModified, etag, data, encoding}`. |
| Put Object | `{key, size, contentType}`. |
| Copy Object | `{key, sourceKey}`. |
| Delete Object | `{key, deleted: true}`. Deleting a missing object is not an error. |
| Get Presigned URL | `{key, method, url, expiresAt}`. |

A presigned URL lets whoever holds it download or upload that one object until it expires, without the keys. Treat it as a secret.

## Credentials, Permissions and Audit

**An `s3` resource:**

- Core opens it for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it: by default workspace operators, developers and admins, and anyone it or its folder is shared with to run.
- Its secret access key is hidden in the run's records and output.
- Each node run's use is audited once, as `credential.use`.

The resource's **Endpoint** is the store's address, and **Path-style addresses** names the bucket in the path, as MinIO and most self-hosted stores need. Empty, it is Amazon S3 in the resource's region.

**A backup repository:**

- Whoever the run acts as needs the right to read backup repositories, as on the Backups page: an instance administrator, or **Backup operations** (`backup.operate`).
- Put Object, Copy Object and presigned `PUT` URLs need the right to change the repository.
- Delete Object needs **Backup deletion** (`backup.delete`), as deleting the repository does.
- The node uses the repository's keys, from its write-only or shared variables, which are hidden in the run's records.
- **The backups are read-only.** Restic keeps them under the repository's prefix. Put Object, the destination of Copy Object, Delete Object and presigned `PUT` URLs are refused for any key at or under that prefix: with prefix `restic/office`, `restic/office` and `restic/office/…` are refused, while `restic/officex/…` and `restic/office-old/…` are not. Leading slashes in a key are ignored for this check.
- A repository with no prefix keeps its backups in the whole bucket, so on it the node only reads: writes, copies, deletes and presigned `PUT` URLs are all refused.
- Reads stay allowed everywhere: List Objects, Get Object, presigned `GET` URLs, and copying an object out of the prefix to a key outside it.

**Audit:**

- Node runs that change objects are audited as `flow.node.storage.<operation>`, with the resource or repository, the bucket, the number of objects, and whether it succeeded. That is Put, Copy and Delete, and presigned `PUT` URLs.
- Every node run on a backup repository is audited, reads included.

## Examples

**Folders.** **Prefix** `reports/`, **Delimiter** `/` lists the objects directly in `reports/`, and one `{prefix}` item for each folder below it.

**Save a report.** **Operation** `putObject`, **Key** `reports/{{ $now.toFormat("yyyy-MM-dd") }}.json`, **Content** `{{ JSON.stringify($json) }}`, **Content type** `application/json`.

**Share a file for a day.** **Operation** `presignUrl`, **Key** `exports/inventory.csv`, **Expires after** `86400`.

## Limits and Errors

- Get Object reads at most 700 KiB into the item's JSON, because an item is at most 1 MiB and base64 takes a third more. Larger objects fail the node.
- The node reads and writes object contents as JSON text or base64; it does not take or give files under `binary`. To get a larger object as a file, make a presigned `GET` URL and download it with [HTTP Request](http-request.md) and **Response format** `binary`, which keeps the response as a file (a store on a private network needs its host allowed, see [Private Networks](http-request.md#private-networks)). To write an item's file, [Extract from File](extract-from-file.md) with **Format** `base64` gives its contents for **Content**, up to the item limit.
- Text that is not UTF-8 fails the node: read it as base64.
- Put Object writes at most 16 MiB.
- List Objects gives at most 10,000 items.
- Requests never follow redirects or use a proxy. Cloud metadata addresses are always refused. Private networks are allowed, since the resources are the workspace's own stores.
- A store's error fails the node with its status and code, such as *S3 404 NoSuchKey*.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
