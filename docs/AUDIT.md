# Audit trail

WeManageIt records who did what in one audit trail: configuration changes, every API operation, executions, reads of sensitive data, failed sign-ins and refused requests. Entries are chained so a changed or removed entry shows up, and the trail can be filtered, exported and forwarded to syslog servers and SIEMs. Administrators read it under **Overview → Activity**; settings, verification and forwarding are on the same page.

## What is recorded

| Category | What | Written by |
| --- | --- | --- |
| `request` | Every API operation that can change something (any method but GET, HEAD and OPTIONS), by sessions, API keys, run tokens and the CLI alike. Error reports from the web app and WeManageIt Desktop (`POST /api/client-errors`) are the one exception: they change nothing, so they go to Core's log ([Logs](LOGS.md)), not the trail | The audit trail, **before** the operation runs |
| `access` | Reads of logs, inspections, Compose sources and container definitions, host file contents, snapshots, downloads, exports, secret reveals, process lists, and every WebSocket (terminals, co-editing, the WebSocket API) | The audit trail, before the read |
| `change` | Configuration changes with their own wording (`stack.deploy`, `registry.update`, `settings.update` …) | Each module |
| `identity` | Sign-ins, account, role, factor and policy changes (`auth.*`, `user.*`, `iam.*`) | The authentication module |
| `execution` | Queued, started, finished and cancelled executions (`job.*`) | Jobs & Executions, in the same transaction as the job |
| `authentication` | Refused sign-ins and credentials: invalid or expired sessions, API keys and tokens, wrong codes (`auth.failed`) | The audit trail, after the response |
| `authorization` | Requests refused for permission, missing request protection or cross-origin (`access.denied`) | The audit trail, after the response |

Each entry has the person (name and ID), the connecting address, the action, the resource, the outcome, a category, the time and details. The Activity page lists the action with its category and time under it, the person with their address under it, the resource (cut short; **Details** shows it in full) and the outcome. A request that a [permission or right](PERMISSIONS.md) raised to a higher role records which one (`delegation`) and the person's own role.

### Scripts on Server hosts

A [Script on Server hosts](ACTIONS.md#scripts-on-server-hosts) records `action.host.start` when a run starts, `action.host.cancel` when it is cancelled, and one `action.host.run` (category `execution`) for each Server the script was sent to, with the Action, the run, the deployed version, the script's SHA-256, the Server, its status and exit code, the user it ran as and whether it ran without an Approval (`waived`). The script's output is not in the trail; it is kept with the run. Turning on **Run Without Approval** records `action.approval.waived` (category `change`, with the version and SHA-256), each run it lets start without an Approval records it again (category `execution`, with the run), and turning it off records `action.approval.required`. Approving or rejecting a run is recorded by Approvals.

### Operations are recorded before they run

Before an API operation that can change something runs, an entry with outcome `started` is written with the operation's route and title, its query parameters and its JSON body (up to 64 KiB). **If that entry cannot be written, the operation is refused** (`503`) and nothing changes, so there is no change without a record. A busy database is waited for: the operation waits up to 30 seconds for the entry, trying again when a connection could not be opened or the server had no free connection slots. It is refused at once when the database rejects the entry, and after 30 seconds otherwise; Core's log then says why (`Audit: the started entry could not be written`), with how many pooled connections were in use. When the response is complete the entry gets its outcome and status:

| Outcome | Status |
| --- | --- |
| `success` | 1xx–3xx (a WebSocket that closed normally is `success` with status 101) |
| `accepted` | 202 (queued; the execution's own `job.*` entries follow) |
| `denied` | 401 or 403 |
| `rejected` | Other 4xx, with the error message |
| `failed` | 5xx, with the error message |
| `interrupted` | Core stopped before the response finished; set at the next start, or after 24 hours |

Configuration changes made with `platform.AuditTx` (general settings, authentication settings, audit settings and destinations, and everything added since) write their entry in the same transaction as the change, with the values **before and after**. Each operation's write-only fields (webhook addresses, header values, connection strings, SNMP keys, backup repository variables, imported backups, and the environment values, commands, arguments and Compose files of what is deployed or run …) are replaced by `[redacted]` in its recorded body whatever they are called, as the module declares them. Values under secret-looking names (passwords, secrets, tokens, keys, credentials, certificates, cookies, recovery codes, connection strings, routing and integration keys, header values, and addresses under a destination or webhook) and strings that look like WeManageIt keys or PEM blocks are replaced by `[redacted]` in every detail and body before they are stored or forwarded. When these rules widen, entries already stored are redacted again at the next start ([details](security/06-audit-redaction.md)). Bodies whose keys are names people choose, so name-based redaction cannot catch the values, are not recorded at all: Kubernetes Secret forms and changes and manifest applies record which keys and objects changed instead.

### Refused requests

Every 401 and 403 that nothing else recorded becomes an `authentication` or `authorization` entry with the method, path, error, user agent and, when known, the person. A handler that records its own refusal (such as a wrong password, `auth.login failed`) is not recorded twice. To keep a password-guessing script from flooding the trail, each address records at most 20 refusals of each kind a minute; the next entry after that minute says how many were skipped.

## The chain

Within a few seconds of finishing, each entry is **sealed**: it gets the next sequence number and a digest, an HMAC-SHA-256 over the previous entry's digest and every field of the entry. The HMAC key is derived from Core's master key, so someone who can write to the database but cannot read the master key cannot recompute digests to hide a change.

- Changing a sealed entry makes its digest wrong.
- Removing one leaves a gap in the sequence.
- Entries are sealed in the order they finish, by one sealer at a time, so a transaction that commits late cannot be inserted behind sealed entries.
- Entries still running (`started`) are sealed when they finish.

**Verify Chain** (`GET /api/audit/verify`) recomputes every digest and reports the problems by sequence number. It also gives the head (the last sequence number and digest). Removing the most recent entries cannot be detected from the database alone: compare the head with an exported copy or with a destination that receives the trail (each forwarded entry carries its sequence number and digest). The page states which entries were checked, when, the result, and what was not checked: entries waiting to be sealed and entries that retention removed.

When the [master key](MASTER-KEY.md#the-audit-trail) is replaced, a link closes the segment and the chain goes on under the new key. Verify checks every segment and link, and lists the links.

Every hour that the chain grew, Core signs its head with an Ed25519 key derived from the master key and records it as an `audit.head` entry, which goes to every destination whatever its categories and to the service log. Verify reports the public key (`signingKey`). The anchor that retention moves is keyed too, so moving it by hand shows up as a problem. When stored entries are redacted again, an `audit.redact` entry records the head that was replaced. When a tenant is erased ([Tenants](TENANTS.md#erase-a-tenant)), its entries lose their words, the chain is sealed again and an `audit.erase` entry records the replaced head.

## Filters and export

`GET /api/audit` (newest first, 200 per page, `before=<id>` for the next page, `limit` up to 500) and the Activity page filter by:

- `actor` — a username, exactly (case-insensitive);
- `action` — an exact action, or a prefix ending in `.` or `*` (`auth.`, `stack*`);
- `resource` — text the resource contains;
- `outcome` — an exact outcome (`denied` also matches `denied: …`), or `failure` for anything but success;
- `category` — one of the categories above;
- `q` — text anywhere, including the details;
- `from` and `to` — RFC 3339 times or dates (`to` includes the whole day).

`GET /api/audit/export` returns the entries matching the same filters, oldest first, up to 100,000, as JSON lines (`format=jsonl`, in the [format shared across products](#one-format-across-products)) or CSV (`format=csv`), with sequence numbers and digests. CSV values that a spreadsheet would run as formulas are prefixed with `'`. Exports and verifications are themselves audited.

## Forwarding to syslog and SIEM

Destinations receive new entries within seconds:

| Kind | Address | Transport | Formats |
| --- | --- | --- | --- |
| Syslog | `host:port` | `udp`, `tcp` or `tls` (RFC 6587 octet counting on TCP and TLS) | `rfc5424` (RFC 5424 header with a `wmi@32473` structured-data element and the entry as JSON), `cef` (ArcSight Common Event Format, with WeManageIt as both device vendor and product), `json` |
| HTTP | `http(s)://…` | HTTPS with the system's or a given certificate authority | `json` (newline-delimited) or `splunk` (HTTP Event Collector envelope) |

- Audit entries use the `authpriv` facility; refusals and failures have severity *warning*, the rest *notice*. Core and worker logs (when **Core and worker logs** is chosen) use `daemon`.
- An HTTP destination can send one header, such as `Authorization: Splunk <token>`. Its value is encrypted and never shown again.
- **Categories** limits what is sent; none sends everything.
- A new destination starts at the newest entry, or with the whole history when **Also send the existing history** is chosen.
- Delivery is **at least once**: a destination's position moves only after it accepts a batch of up to 500. A destination that fails is retried with backoff (up to 15 minutes) and catches up when it returns; its last error and how far behind it is are shown.
- **Send Test** sends one `audit.destination.test` entry and shows the destination's error.

### One format across products

WeManageIt and WeStreamIt write audit entries as JSON with the same field names, so one search in a SIEM covers both. It applies to forwarded entries in the `rfc5424`, `json` and `splunk` formats (for Splunk, inside `event`) and to the JSON lines export. CEF and CSV keep their own columns.

| Field | What |
| --- | --- |
| `schema` | The format and its version, always `wemanageit.audit/1` |
| `product` | The product that wrote the entry, here always `WeManageIt` |
| `id`, `seq` | The entry's number, and its place in that product's chain |
| `at` | When, in RFC 3339 |
| `category` | One of the [categories](#what-is-recorded) |
| `actor`, `actorId`, `address` | Who, their ID, and the address they connected from |
| `action`, `resource`, `outcome` | What was done, to what, and how it ended |
| `details` | More about it, as JSON |
| `digest` | The entry's digest in the chain |

- Within version 1 a field is only ever added, never renamed, removed or given another meaning. Ignore fields you do not know.
- Forwarded entries also have `source`, always `audit`, and leave out fields that are empty. An export has every field in the table, with `null` for a `seq` or `details` there is none of.
- `id`, `seq` and `digest` belong to one product's trail. Tell entries of two products, or two installations, apart by `product` and the sending host.
- Core and worker logs sent to the same destination have `source` `service` and no `schema` or `product`: they are not audit entries.

## Retention

By default the trail is kept forever. With **Keep entries for** set (30–3650 days), sealed entries older than that are deleted hourly, but only once every enabled destination has forwarded them. The digest of the last deleted entry becomes the chain's anchor, so verification continues from it, and the deletion is itself recorded (`audit.prune`).

**Record reads** turns the `access` entries off when they are not wanted.

## API

| Operation | Purpose |
| --- | --- |
| `GET /api/audit` | Entries, filtered and paged |
| `GET /api/audit/facets` | People and actions for the filters |
| `GET /api/audit/export` | JSON lines or CSV |
| `GET /api/audit/verify` | Verify the chain |
| `GET`/`PUT /api/audit/settings` | Retention and read recording |
| `GET`/`POST /api/audit/destinations`, `PUT`/`DELETE …/{id}`, `POST …/{id}/test` | Forwarding |

All need an administrator, or for reading, verifying and exporting the **Auditing** right (the Auditor, Security analyst and DevOps templates in [Permissions](PERMISSIONS.md#rights)). The Activity page itself opens for administrators only, so holders of the right read the trail through the API or the CLI.

## Limits

- The trail lives in Core's PostgreSQL database. Someone with the master key and write access to the database could rewrite history and recompute the chain; forward the trail to a system they do not control to protect against that.
- Request bodies over 64 KiB and non-JSON bodies (uploads) are noted but not stored.
- Reads are recorded for the operations listed above, not for every GET.
- Public endpoints that authenticate on their own (agent check-ins, webhook deliveries, app traffic) keep their own records (agent state, delivery receipts, run history) rather than API request entries; their refusals are still recorded.
