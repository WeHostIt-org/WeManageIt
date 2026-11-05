# Flows

A **Flow** is a workflow of steps: inline scripts in any [Action runtime](ACTIONS.md#runtimes), saved Actions and other Flows, arranged in order, in loops and in branches. Each run is one execution that you can watch step by step. Flows live in [automation workspaces](WORKSPACES.md) next to Actions, Procedures and Schedules. Schedules and Git webhooks can start them.

Flows are stored in the [OpenFlow](https://www.windmill.dev/docs/openflow) format, so definitions can be exported and imported as JSON or YAML. This is not Windmill compatibility: WeManageIt runs the subset described here.

## Building a flow

Open **Automation → Flows** and choose **New Flow**. The graph runs top-down, from **Inputs** to **Result**.

- **Adding steps:** the **+** between steps adds one. Inside loops and branches, each lane has its own **+**.
- **Editing a step:** selecting a step opens it on the right.
- **Selecting several steps:** Ctrl-, ⌘- or Shift-click. **Move up** and **Move down** reorder them within their list. **Duplicate** copies them with new IDs, nested steps included. **Delete** removes them. **Group** puts consecutive steps of one list in a named group that collapses to one row.
- **Notes:** **Add Note** adds a Markdown sticky note. On a wide canvas, notes can be dragged anywhere; on a narrow one they stack above the steps.
- **Subflows:** a subflow step has **Expand**, which shows the other Flow's steps inside the graph, and **Open**, which goes to it.

| Step | Does |
|---|---|
| Script | Runs inline code in any Action runtime: TypeScript on Deno, Bun or Node.js, Python, Go, Rust, PHP, C#, Java, Ruby, R, Bash, PowerShell, Nushell, SQL, DuckDB, Ansible, browser automation or a container image. Container runtimes need a server. Steps in different languages can follow each other. |
| Action | Runs the deployed version of an Action in the workspace. |
| Subflow | Runs another Flow of the workspace as one step. |
| For loop | Runs its steps once per item of a list, in order or in parallel (up to 16 at once). |
| While loop | Repeats its steps until one meets its stop condition, at most 1000 times. |
| Branch to one | Runs the first branch whose condition is true, or the default branch. |
| Branch to all | Runs every branch, in order or in parallel; the result lists their results. |
| Pass through | Returns the previous result. |
| Plugin step | Runs a step an installed plugin adds (plugin API 4), such as **Create an order**, for one of its connections. Its inputs are checked against the fields the plugin declares, and its result against the outputs it declares. It runs in the coordinator as the administrator who started the run, and is recorded in Activity as `plugin.call`. See [Plugins: Flow steps](PLUGINS.md#flow-steps). |

A script step's `main` function takes its inputs and returns its result, as in an Action. Scripts use the same [dependencies](ACTIONS.md#dependencies), shared modules and run token as Actions.

## Inputs and results

The **Inputs** tab defines the flow's inputs with the same editor as Actions. Runs fill them through a generated form, Schedules and webhooks use their defaults, and callers send them as JSON.

Each input of a step is a value, or a JavaScript **expression** over:

| Name | Is |
|---|---|
| `flow_input` | The flow's inputs. In loops, `flow_input.iter.value` is the item and `flow_input.iter.index` its position. |
| `results.<id>` | The result of an earlier step, by ID. |
| `previous_result` | The previous step's result. |
| `error` | In the failure handler: `message` and `step`. |
| `result` | In stop conditions: this step's result. |

Expressions run in Core with goja, a JavaScript engine for Go, with no network, files or timers. Each one may take at most a second.

The run's result is the last step's result. A loop's result lists its iterations' results.

## Step options

Under **Options** on each step:

- **Retries:** tries a failed step again, up to 20 times, waiting a fixed time or a growing one (**Back off** multiplies the wait after each try).
- **Timeout:** stops each try after this many seconds.
- **Cache:** reuses the result for the same inputs for this long. Steps are cached per flow and step definition.
- **Sleep:** waits this many seconds after the step, up to 6 hours.
- **Skip when:** skips the step when the condition is true.
- **Stop when:** ends the run after the step when its condition holds for the step's result. Inside a loop, it leaves the loop instead, so a while loop ends this way. The run can be marked skipped, or failed with a message.
- **Continue when it fails:** the step's result becomes `{"error": {"message": …}}` and the flow goes on. Loops and parallel branches have **Keep going** for their iterations and branches.
- **Mock in test runs:** in test runs, the step returns a pinned result without running. Saved runs, Schedules and callers always run it.
- **Priority:** orders the step's executions among waiting work (−100 to 100; higher first).
- **Worker tag:** runs a script or Action step on [workers](WORKERS.md) with the tag, instead of the script's own placement.
- **Delete its arguments, output and result once the Flow has used them:** for steps that handle secrets. The flow passes the result on, then deletes the step's execution arguments, output and result, and keeps no copy in the run's records or the step cache. The step shows *deleted after use*.
- **Wait for an approval after this step:** the run pauses, holding nothing, until someone approves; **Add a step → Approval** adds a step that only waits. See [Approvals](APPROVALS.md).

**Settings** has the flow-wide options:

- **Return early after:** a step whose result goes back to the caller as soon as it finishes, while the rest of the flow continues. `POST /api/flows/{id}/call` returns it with `early: true`.
- **When a step fails:** a failure handler step runs with `error.message` and `error.step`. Its result becomes the run's result, and the run still fails.

## Running

- **Test** runs the editor's version without saving it, with mocks.
- **Run** runs the saved version. The flow must be saved first.

Both open the run in **Runs**: the graph shows each step's state, and loop steps show how many times they ran. Selecting a step shows its result, errors, attempts and its executions.

- **Executions:** each run is a `flow.run` execution in Jobs & Executions, whose output narrates the steps. Script and Action steps are child executions, which can run on any server. Expressions, branches, loops, waits and subflows run in the coordinator.
- **Limits:** Flow coordinators have their own slots outside the worker limit: 32 by default, set with `flowSlots` in the execution settings. Procedures have up to four. A saved OpenFlow Flow runs one run at a time, as Actions do; a graph Flow runs up to its concurrency limit ([Graph Flows](#graph-flows)). Test runs count against neither.
- **Stopping:** **Cancel the Run** cancels its pending steps and asks running ones to stop, or stops a run waiting for an approval. The execution timeout covers each execution, waits and sleeps included.
- **Restart:** a finished run can restart from one of its top-level steps (**Restart From This Step**), with the same inputs: the steps before it keep their results, and the rest run again, with the run's version or the latest saved one. A step whose result was deleted after use runs again when restarting from it or before it; restarting after it leaves it without a result. `POST /api/flow-runs/{job}/restart` takes `{from, latest}`.
- **Approvals:** a run waiting for an approval ends its execution; it resumes on a new one once the approval is answered, keeping the results of finished steps. The run view shows the prompt.

## OpenFlow

**Export YAML** and **Export JSON** download the definition, and **Import** reads one in either format, showing what is wrong with it. Steps are `value.modules`. Their types are `rawscript`, `script`, `flow`, `forloopflow`, `whileloopflow`, `branchone`, `branchall`, `identity` and WeManageIt's `plugin`, with `input_transforms`, `stop_after_if`, `skip_if`, `sleep`, `cache_ttl`, `timeout`, `retry`, `mock`, `continue_on_error` and `suspend`. The flow-wide fields are `failure_module` and `early_return`.

WeManageIt adds fields that other OpenFlow readers ignore:

- `x-wmi-runtime` and `x-wmi-settings` on script steps: runtimes OpenFlow has no language for, such as R, browser automation and container images, and their server, image and connection
- the step type `plugin`, whose `path` is `plugin:<plugin>:<step>`, with `x-wmi-connection` naming the plugin's connection
- `value.notes` and `value.groups`

`script` and `flow` paths name an Action or Flow of the workspace by name or ID.

## Graph Flows

A Flow's `kind` is `openflow` (steps in a list, as above) or `graph`: nodes joined by connections, each with a position on the canvas. Both kinds run on the same job queue and workers, and their runs appear in the same places. In the app an OpenFlow Flow is an **Outline Flow** and a graph Flow a **Builder Flow**: **New Flow** makes a Builder Flow, and **New Flow ▾ → Outline Flow** makes the other kind.

### The Flow Builder

The **Flow Builder** is the canvas view of a Builder Flow. It is not the same thing as [Build runners](BUILDERS.md), which run image builds. A Builder Flow's **Flow** tab has three views of the same document:

- **Builder:** the canvas. The node panel on the left lists the node types by group (Triggers, WeManageIt, Flow, Data, Files, Plugins) and has a search box. Drag a node onto the canvas, or click it (or press Enter in the search) to add it after the selected node, connected. Dragging a connection onto empty canvas opens the panel to add and connect a node there.
- **Outline:** the nodes in run order, with branches indented under the output they hang from. It suits phones and reviews; on a phone a Flow opens here.
- **JSON:** the graph document. **Apply** checks its shape before replacing the Flow; saving checks it fully.

On the canvas:

- **Connections** go from an output on a node's right to an input on another's left. If has True and False outputs, Switch one per rule plus Fallback, Merge one input per joined branch, and a node set to send errors to an output has an extra Error output. Connections into a trigger, from a node to itself, or that would make a loop are refused with the reason.
- **Groups** (**Group**, Ctrl+G) put a named frame around nodes. Dragging the frame moves them, double-clicking the name renames it, and the arrow collapses the group to one card. **Ungroup** is Ctrl+Shift+G.
- **Notes** (**Note**) are sticky notes in five colours. Double-click one to edit it, and drag its corner to resize it. Notes never run.
- **Tidy Up** lays the Flow out left to right with ELK, keeping groups together.
- **Copy and paste** go through the clipboard as JSON, so they work between Flows and browser tabs. Pasted nodes get new IDs and names ("Merge 2") and keep the connections between them.
- **Undo and redo** keep 100 steps while the Flow is open; one drag is one step.
- After a test or run, each node shows its state and how many items it output, and each connection its item count.
- Selecting one node opens its details on the right (see [Node details](#node-details)). Enter or a double-click opens them expanded; Shift+Enter runs the node.

#### Node details

A node's details have three tabs, or three columns when expanded (**Expand**, Enter on the canvas; Esc goes back):

- **Input:** the items that reached the node in the run shown on the canvas, from its first input or any earlier node (**From**). A node with no run data opens on Settings instead.
- **Settings:** the node's name, a credential picker for each slot its type declares, its parameters, and **Node Settings** (how it runs, on error, retries, Disabled, notes, Delete Node). Text and expression parameters preview their value for item 1 of the run as you type. **fx** turns a number, switch or choice into an expression.
- **Output:** the items it sent out, per output (**True (1)**, **False (2)**), with its state, item counts and time in the header.

Items show as a **Schema** of fields (merged across the first 20 items, with a stepper through them), a **Table** (nested objects flattened, up to 12 columns), **JSON**, or, when they have files, **Files** (see [Binary Data](#binary-data)), 50 at a time with **Load More** up to 500. Drag an Input field onto a parameter to map it: into text and expressions it goes in at the cursor as `{{ $json.field }}` (or `{{ $("Node").item.json.field }}` for an earlier node); a number, switch or choice becomes that whole expression. Hovering a tab while dragging switches to it. With the keyboard, Enter on a field copies its expression.

**Pin Data** keeps the node's output (its first output, up to 10,000 items) in the Flow's `pinData`, so test runs use it instead of running the node. **Edit** changes pinned items as JSON (a list of items; plain objects become each item's `json`), and **Unpin** removes them. Pinning is a change to the Flow, so it can be undone and needs saving; production runs ignore pinned data.

The run button has two modes:

- **Run This Node** reuses the run shown on the canvas for the nodes before this one and runs only this node. With no run yet, it runs to here.
- **Run to Here** runs from the trigger through the nodes this one depends on, and this node, asking for the Flow's inputs first if it has any.

Both are test runs (`POST /api/flows/test` with `destination`, and `reuse` for Run This Node) and show on the canvas. Credential pickers appear only for node types that declare credential slots.

Press **?** on the canvas for every keyboard shortcut. Shortcuts work while the canvas has focus, never while you type in a field.

An Outline Flow's **Builder** view previews how it would convert. **Convert to Builder** saves the converted Flow as a new version, and **Versions → Restore** brings back the Outline version. The **Versions** tab lists every saved version of either kind. If someone else saves the Flow you have open, it reloads; if you have unsaved changes, a banner offers **Load Their Version** instead.

**Items.** Nodes pass items along their connections. An item is `{json, binary, pairedItem}`: a JSON object, references to files in the [binary data store](#binary-data), and the input items it came from. What a script or Action returns becomes items: an object is one item, a list of objects one item each, and anything else one item `{result: value}`. A node outputs at most 10,000 items on each output, an item is at most 1 MiB, and a run's items are at most 64 MiB in all; the bytes of their files do not count towards these sizes, only the references.

**Scheduling.** A node runs once every connection into it has finished. Nodes that are ready run at once, up to `settings.parallelism` (default 4, at most 16). A node no items reach is skipped, and so are the nodes after it. A Merge in first-to-arrive mode runs as soon as one input has items. The run's result is the output of the node that finished last among those with no connections out.

**Node settings.** Each node can:

- run once for all its items, or once per item (`mode: perItem`), up to `itemParallelism` items at a time
- retry (`retry: {attempts, seconds, multiplier}`) and time out (`timeout`, in seconds)
- on error, stop the run (the default), continue with its input items, or send the failure to its `error` output (`onError: stop | continue | errorOutput`)
- be skipped by a condition (`skipIf`), or be disabled and pass its items on
- output an empty item when it outputs nothing (`alwaysOutputData`), or run for its first item only (`executeOnce`)
- choose a worker tag and priority for its child executions

**Expressions.** Parameters take `{{ }}` expressions in JavaScript, such as `{{ $json.customer.email }}` or `Due {{ $now.plus({days: 7}).toFormat("d MMMM") }}`. See [Expressions](#expressions) below.

**Nodes.** `GET /api/flows/node-types` lists them:

| Node | Does |
|---|---|
| Start | Where a run begins, with the Flow's inputs as its item. |
| On Failure | Runs when the run fails, with `{error: {message, node}}`. |
| Code | Runs a script in any Action runtime, in the sandbox, as a child execution. |
| Run Action | Runs an Action of the workspace with inputs. |
| Run Flow | Runs another Flow, of either kind, inside this run. |
| Plugin Step | Runs a plugin's Flow step. |
| If | Sends each item to its `true` or `false` output. |
| Switch | Sends each item to the first rule it matches (or to every matching one), with a fallback. |
| Merge | Joins 2 to 10 inputs: append, combine by position, combine by a key (inner, left or outer), all combinations, choose one input, or the first to arrive. |
| Split Out | Turns a list into one item per entry. |
| Aggregate | Gathers every item into one, as a list under a field. |
| Wait | Waits for a time, until a date or for a webhook, up to 30 days. |
| Approval | Waits for someone to approve, as an OpenFlow approval step does; each item gets the response as `approval`. |
| No Operation | Passes its items on. |

Nodes name credentials by slot (`credentials: {slot: id}`). Credentials v2 resolves them, and their values are masked in records and logs.

**Runs.** Each node's run is recorded with:

- its state: `succeeded`, `failed`, `skipped`, `pinned`, `continued` or `waiting`
- its timing and attempts
- its child executions
- its item counts on each input and output

`GET /api/flow-runs/{job}/nodes/{path}` pages through a node's items, with secrets masked. A run waiting for an approval resumes on a new execution and keeps the outputs of finished nodes. Restarting from a node keeps the outputs of every node not downstream of it.

**Pinned data.** `pinData` maps a node's ID to items the node outputs instead of running. It applies to test runs only.

**Concurrency.** A graph Flow allows up to `settings.concurrency` runs at once (default 10, at most 100). Starting another while that many are running is refused with 409. Schedules still run a Flow one at a time, and test runs don't count.

**Versions.** Every save of either kind keeps a version. `GET /api/flows/{id}/versions` lists them, and restoring one saves it as a new version.

### Binary Data

Items carry files by reference. An item's `binary` maps names to files:

```json
{"json": {"customer": "acme"}, "binary": {"data": {"id": "7c0e…", "mimeType": "application/pdf", "fileName": "invoice.pdf", "size": 48213}}}
```

The bytes are in the instance's binary data store; only the reference travels with the item. Nodes that take a file name it with **Binary property**, `data` unless set, and `{{ $binary.data.fileName }}` reads a reference in expressions.

| Files come from | Files go to |
|---|---|
| [Read File](flow-nodes/read-file.md), [Convert to File](flow-nodes/convert-to-file.md), [Compress](flow-nodes/compress.md), [Decompress](flow-nodes/decompress.md) | [Write File](flow-nodes/write-file.md), [Extract from File](flow-nodes/extract-from-file.md), Compress, Decompress |
| [HTTP Request](flow-nodes/http-request.md#files) responses kept as files | HTTP Request `binary` and `multipart` bodies |
| [Webhook](flow-nodes/webhook.md#files) and [Form](flow-nodes/form.md#file-fields) uploads | [Respond to Webhook](flow-nodes/respond-to-webhook.md) with `binary` |
| [Code](flow-nodes/code.md#files)'s `$files.write`, and pinned files | Code's `$binary` readers |

#### The Store

- **Encrypted:** each file's bytes are encrypted with AES-256-GCM in 64 KiB chunks, with keys derived from Core's vault. A stored file that was changed, cut short or reordered does not open: *the stored file is damaged*.
- **Stored once:** bytes are stored under a keyed hash (HMAC-SHA256) of their content, so the same content is stored once however many files use it, and a stored name says nothing about the content without the key. Each file has its own random ID, name, type and workspace.
- **Where:** on Core's disk, in `DATA_DIR/flow-binary` (the default), or in an S3 [Backup Repository](BACKUP-POLICIES.md), under a prefix (`wmi-flow-binary` unless set) below the repository's own prefix.
- **Changing the store** applies to bytes stored from then on. Files already stored stay where they are and are read from there, and bytes already stored are reused wherever they are, so keep the old store until its files are swept.

#### Settings → Flows

Instance administrators set where files go, and how large they may be, in the **Binary Data** card of **Settings → Flows**:

- **Store:** **Core's Disk**, or **S3 Backup Repository** with a **Backup Repository** of kind S3 and a **Prefix**. The repository's bucket and access keys are used.
- **Largest file (MiB)** and **Files one run may write (MiB)**: the limits below.
- **Files**, **Stored** and **Store now**: how many files the store holds, how many bytes, and where new files go.
- **Test Store** writes a small file to the store as set, reads it back and removes it, so you can check a store before you **Save**.

The **Private Hosts** card on the same page lists the hosts on private networks that [HTTP Request](flow-nodes/http-request.md#private-networks) may call.

The same settings are `GET` and `PUT /api/flows/settings`:

```json
{"privateHosts": [], "binary": {"store": "s3", "repository": "<repository ID>", "prefix": "wmi-flow-binary", "maxFileMiB": 256, "maxRunMiB": 1024}}
```

`store` is `local` or `s3`; saving `s3` checks that Core can reach the repository. `GET` also gives `binaryUsage` (`files`, `bytes`) and `s3Repositories` (`id`, `name`, `provider`, `bucket`), which are read-only. `POST /api/flows/settings/binary/test` with the `binary` object tests a store and answers `{"ok", "message"}`.

#### Limits

| Limit | Value |
|---|---|
| One file | 256 MiB by default; 1 to 512 MiB. |
| The files one run writes, in all | 1 GiB (1,024 MiB) by default; 16 to 8,192 MiB. Bytes already in the store count too. |
| A file a node reads into memory (Extract from File, Code's `$binary`) | 64 MiB. |
| A file Respond to Webhook sends | 10 MiB. |
| An archive Decompress unpacks | 10,000 entries, expanding to at most 200 times its size. |
| Uploads to a Webhook or Form | 32 MiB per request, and 20 files. |

Over a limit, the node fails with the limit and where to change it: *the file is over the 256 MiB limit for one file (an instance admin sets it under Settings → Flows → Binary Data)*.

#### Retention

- A run refers to the files its nodes' items carry. When [execution retention](JOBS.md#retention) removes the run, its references go with it.
- A Flow refers to the files in its pinned data, while the Flow exists or is in the trash.
- Once an hour, a sweep removes files that nothing refers to and that are over 24 hours old, then the stored bytes no file uses that are over 24 hours old. The 24 hours keep the files of runs that are still writing them. Each sweep that removes something is audited as `flow.binary.sweep`.

#### Files in Node Details

When a node's items have files, the **Schema** view shows each item's files under its fields and the **Table** view in a **Files** column; both open the **Files** view. It lists every file with its item, its name under `binary` and its size, and previews the one chosen:

- PNG, JPEG, GIF and WebP images, PDF, audio and video, as they are;
- text, JSON, XML, YAML, NDJSON, JavaScript, SQL and SVG, as text: the first 256 KiB, with CSV and TSV as a table of up to 100 rows, and JSON indented;
- other types by their name, type and size only.

**Download** saves the file.

#### Pinned Files

Pinned data can carry files. Pinning a node's output keeps its items' file references, and saving the Flow keeps the files while the Flow does. To pin a file of your own, upload it with `POST /api/flows/{id}/pinned-files`, as `multipart/form-data` in the field `file`. The answer is its reference, `{id, mimeType, fileName, size}`, to put under an item's `binary` with **Edit**. A file over the limit for one file gets 413.

#### Security

- `GET /api/flow-runs/{job}/files/{file}` serves a file a run's items carry, and `GET /api/flows/{id}/pinned-files/{file}` one in a Flow's pinned data. Each serves only files that run or Flow refers to; any other ID gets 404. Like every Flow route, they are for instance administrators.
- A file is a download by default: `Content-Disposition: attachment`, sent as `application/octet-stream`, with the stored type in `X-WMI-Content-Type`.
- `?inline=1` shows a preview, for the types that have one. Images, audio and video keep their type, and PDF is `application/pdf`. Text, including SVG and HTML, is always `text/plain; charset=utf-8`, so it never renders. Other types are still downloads.
- Every file is sent with `X-Content-Type-Options: nosniff` and a `Content-Security-Policy` that sandboxes it (for PDF, one that lets nothing but the PDF itself load), so a file never runs with WeManageIt's origin.
- Nodes read only files of the run's own workspace. A reference copied into pinned data or an item from another workspace gives nothing: the Flow does not keep that file, and a node that reads it fails with *the file "x" is not in the binary data store*.

### Graph Node Reference

Each core node has a page of its own in [Flow Nodes](flow-nodes/README.md): its parameters, the items it takes and gives, examples, and the limits it enforces. The index lists every node with its type and group. Each node type's `docs` field in `GET /api/flows/node-types` names its page.

### Expressions

Any text parameter of a graph node can hold `{{ }}` expressions in JavaScript. A parameter that is one expression keeps its value's type (a number stays a number, an object an object); text with several expressions joins them as text, with objects written as JSON. A date written into text becomes its ISO form. Expressions are checked when the Flow is saved, and the problems name the node.

| Helper | Gives |
|---|---|
| `$json` | The current item's JSON. |
| `$binary` | The current item's files: `id`, `mimeType`, `fileName`, `size`. |
| `$itemIndex` | The current item's position in the input, from 0. |
| `$input.all()`, `.first()`, `.last()`, `.item` | The node's input items, and the current one. |
| `$("Name")`, `$node["Name"]` | An earlier node. `.item` is the item of that node the current item came from (following `pairedItem`), or its first item when there is no pairing; `.json` is that item's JSON. `.all()`, `.first()`, `.last()` are its first output; `.isExecuted` says whether it has run. Reading a node that has not run, or that does not exist, is an error that names it. |
| `$now`, `$today` | Now, and the start of today, as `DateTime` in the Flow's time zone. |
| `DateTime`, `Duration` | Dates and lengths of time; see below. |
| `$vars` | Shared Values that are not secret, by name: every one for an instance administrator, else those the Flow's workspace allows. |
| `$secrets` | Not available. Secrets are never readable from expressions: give the node a credential instead. An expression that names `$secrets` does not save. |
| `$flow` | `id`, `name`, `version`, `workspaceId`, `timezone`. |
| `$execution` | `id`, `test`, and `mode` (`test` or `production`). |
| `$ifEmpty(value, fallback)` | `fallback` when `value` is undefined, null, `""`, `[]` or `{}`. |

Converted Flows also see OpenFlow's variables: `flow_input`, `results`, `previous_result`, `resume`, `$iter` and `error`.

**Time zone.** `settings.timezone` is the Flow's time zone: an IANA name (`Europe/London`), `UTC`, or a fixed offset (`UTC+2`, `UTC-05:30`). The default is UTC, never the server's own zone.

**Dates.** `DateTime` is an immutable date and time in a time zone, with an API in the style of the Luxon library. It is WeManageIt's own code, in English only.

- Make one with `DateTime.now()`, `local(y, m, d, …)`, `utc(…)`, `fromISO(text)`, `fromSQL`, `fromFormat(text, format)`, `fromHTTP`, `fromMillis`, `fromSeconds`, `fromJSDate` or `fromObject({year, month, …})`. Each takes `{zone}`; `fromISO` and `fromFormat` also take `{setZone: true}` to keep the offset the text gives.
- Read `year`, `month` (1 to 12), `day`, `hour`, `minute`, `second`, `millisecond`, `weekday` (1 is Monday), `ordinal`, `quarter`, `weekNumber` and `weekYear` (ISO weeks), `daysInMonth`, `monthLong`, `weekdayShort`, `zoneName`, `offset` (minutes) and `isValid` with `invalidReason`. Text that does not read as a date gives an invalid DateTime, not an error.
- Change it with `plus({days: 1})`, `minus`, `set({month: 2})`, `startOf("week")` (weeks start on Monday), `endOf("month")`, `setZone("Asia/Tokyo")`, `toUTC()` and `toLocal()`. Adding days, weeks, months or years keeps the time of day across summer time changes, and a day past the end of the new month becomes its last day (31 January plus a month is 29 February in 2024). Adding hours adds exact hours.
- Compare with `<` and `>`, `equals`, `hasSame(other, "day")`, and `diff(other, ["months", "days"])`, which gives a `Duration`.
- Write it with `toISO()`, `toISODate()`, `toISOTime()`, `toSQL()`, `toHTTP()`, `toRFC2822()`, `toMillis()`, `toSeconds()`, `toRelative()` ("in 3 days", "2 hours ago"), `toLocaleString(DateTime.DATE_MED)` and `toFormat("yyyy-MM-dd HH:mm")`.

`toFormat` and `fromFormat` tokens:

| Token | Gives |
|---|---|
| `yyyy`, `yy`, `y` | Year: 2024, 24, 2024. |
| `M`, `MM`, `MMM`, `MMMM` (or `L`…) | Month: 5, 05, May, May. |
| `d`, `dd`, `o`, `ooo` | Day of the month: 7, 07; day of the year: 128, 128. |
| `E`, `EEE`, `EEEE` (or `c`…) | Weekday: 5, Fri, Friday. |
| `H`, `HH`, `h`, `hh`, `a` | Hour: 14, 14, 2, 02; AM or PM. |
| `m`, `mm`, `s`, `ss`, `S`, `SSS` | Minute, second, millisecond. |
| `Z`, `ZZ`, `ZZZ`, `z` | Offset: +1, +01:00, +0100; the zone's name. |
| `q`, `W`, `WW`, `kkkk` | Quarter; ISO week; ISO week year. |
| `X`, `x` | Unix seconds; Unix milliseconds. |
| `'text'` | Literal text; `''` is a quote. |

`Duration` is a length of time: `Duration.fromObject({hours: 1, minutes: 30})`, `fromMillis`, `fromISO("P1DT2H")`. It has `as("minutes")`, `plus`, `minus`, `negate`, `shiftTo("hours", "minutes")`, `rescale`, `toMillis`, `toISO`, `toHuman` ("1 day, 2 hours") and `toObject`. For `as` and `shiftTo`, a month is 30 days, a quarter 91 and a year 365.

**Limits.** Expressions run in Core, on goja, with no network, files or timers. Each one:

- runs for at most a second;
- waits for one of 2 slots per CPU core, shared by every expression in Core, so expressions cannot take every CPU;
- sees at most 16 MiB of data and returns at most 16 MiB;
- nests calls at most 1,000 deep;
- makes strings of at most 1 MiB and arrays of at most about a million elements with the builtins that build them in one call (`repeat`, `padStart`, `join`, `fill`, `Array.from`, typed arrays and `ArrayBuffer`);
- is stopped when Core's memory grows by more than 256 MiB while it runs.

The expressions of one run may use a minute between them; after that, the run's expressions fail. An expression is at most 10,000 characters. OpenFlow expressions have the same limits, apart from the run's minute.

**Autocomplete.** The editor uses three routes:

- `GET /api/flows/expressions/helpers` lists every helper, function and method, with its signature, a description and the text to insert.
- `GET /api/flows/{id}/expressions/context?node=<id>&job=<run>` lists what one node's expressions can read: the fields of `$json` (its first input), and of each earlier node's output, as a run had them (by default the latest run, else the earlier nodes' pinned data). Each field has its path, type, an example clipped to 80 characters, and the expression that reads it, such as `$("Fetch").item.json.customer.email`. It also lists the names of the Shared Values in `$vars` (never their values, and never secrets) and the keys of `$flow` and `$execution`.
- `POST /api/flows/{id}/expressions/evaluate` with `{template, node, job, itemIndex}` previews a template for a node with that run's data, and the same limits. `graph` previews an unsaved graph. The value comes back masked, or `error` says why there is none.

### Converting OpenFlow Flows

- `POST /api/flows/convert` previews the graph an OpenFlow definition becomes.
- `POST /api/flows/{id}/convert` with `{save: true, version}` replaces a saved Flow's definition and keeps the OpenFlow one as a version.

Converting is one way and on demand: nothing converts by itself, and an OpenFlow Flow keeps running as it is. The conversion works like this:

- Steps become nodes in a chain and keep their IDs, so `results.<id>`, `previous_result`, `flow_input` and `resume` keep working in their expressions.
- A for loop becomes a Split Out, the loop's steps run once per item, and an Aggregate takes the loop's ID; `flow_input.iter` becomes `$iter`.
- A conditional branch becomes a Switch whose outputs join in a Merge with the branch step's ID. Parallel branches fan out and join the same way.
- Approvals become Approval nodes, sleeps become Wait nodes, and the failure handler becomes an On Failure trigger.

These stop a Flow converting, and it stays OpenFlow:

- while loops
- stop conditions
- early return
- loops inside loops
- skip conditions on loops and branches
- more than 9 branches

Caching, deleting results after use and resume links are not carried over; the conversion lists them as warnings.

Known differences:

- Inside a converted loop, a branch step's result reads the whole loop's results.
- OpenFlow subflow steps cannot run graph Flows; a graph's Run Flow node runs either kind.
- Exporting as OpenFlow (`/openflow`) is for OpenFlow Flows only; `GET /api/flows/{id}/graph` exports a graph.
- The workspace item detail shows a graph Flow's raw graph.

## API

| Route | Does |
|---|---|
| `GET/POST /api/flows`, `GET/PUT/DELETE /api/flows/{id}` | Flows, versioned. Saving checks the definition and resolves its references (400 lists every problem); deleting moves to the trash, and is refused while Schedules run the flow. |
| `POST /api/flows/{id}/run` | Runs the saved version (202). |
| `POST /api/flows/test` | Runs a definition without saving it (202). A graph test can stop at a node (`destination`) and reuse an earlier run of the same Flow for the nodes before it (`reuse`). |
| `POST /api/flows/{id}/call` | Runs and waits up to 300 seconds for the result or early result. |
| `GET /api/flows/{id}/runs`, `GET /api/flow-runs/{job}` | Runs, and one run with its steps, its state (`waiting` while it waits for an approval) and `currentJob`. |
| `POST /api/flow-runs/{job}/cancel` | Cancels a run, waiting or running. |
| `GET /api/flow-runs/{job}/events` | Server-sent events of the run's output and steps ([HTTP routes](HTTP-ROUTES.md#streaming)). |
| `POST /api/flows/check` | Lists a definition's problems. |
| `GET /api/flows/{id}/openflow?format=yaml`, `POST /api/flows/openflow` | Export and import. |
| `GET /api/flows/languages` | OpenFlow languages and their runtimes. |
| `GET /api/flows/node-types` | Graph node types. |
| `POST /api/flows/convert`, `POST /api/flows/{id}/convert` | Converts OpenFlow to a graph: a preview, or saved. |
| `GET /api/flows/{id}/graph` | Exports a graph Flow. |
| `GET /api/flows/{id}/versions`, `GET /api/flows/{id}/versions/{version}`, `POST /api/flows/{id}/versions/{version}/restore` | Saved versions, and restoring one. |
| `GET /api/flow-runs/{job}/nodes/{path}` | A graph node's input or output items, a page at a time. |
| `GET /api/flow-runs/{job}/files/{file}`, `GET /api/flows/{id}/pinned-files/{file}` | Downloads a file a run's items or a Flow's pinned data carry; `?inline=1` previews it ([Binary Data](#security)). |
| `POST /api/flows/{id}/pinned-files` | Uploads a file for pinned data, in the multipart field `file`, and gives its reference. |
| `GET/PUT /api/flows/settings`, `POST /api/flows/settings/binary/test` | The instance's Flow settings: private hosts and binary data; testing a binary data store. |
| `GET /api/flows/expressions/helpers` | What expressions can use, for autocomplete. |
| `GET /api/flows/{id}/expressions/context` | What one node's expressions can read, with a run's fields. |
| `POST /api/flows/{id}/expressions/evaluate` | Previews an expression for a node with a run's data. |

Flows are administrator-only, like Actions; their runs act as the administrator who started them. Workspace members read Flows, their runs and steps through the workspace.

## Not included

- Durable workflows written as code: write them as [workflow Actions](ACTIONS.md#durable-workflows) instead.
- Running a Flow as a step of a Procedure.
- Editing a flow together live, as Actions allow.

## Verification

- `internal/modules/flows` tests cover expressions (values, objects, template strings, errors and a runaway loop stopped after a second), definition checks and failure messages. They also cover graph Flows:
  - graph checks: cycles, handles, duplicate names and IDs, and the error output
  - graph templates and items
  - every Merge mode
  - converting OpenFlow: a loop, a branch, and what stops a conversion
- `internal/server` `TestFlows` runs real Deno steps through the server. It covers:
  - inputs, an inline script and an Action, and a parallel for loop
  - conditional and parallel branches, and a while loop ended by a stop condition
  - retries with continue on error, a step timeout, a cached step, a skipped step and a sleep
  - a subflow, and early return through the call endpoint
  - a failure handler that receives the script's error, and a top-level stop that marks the run skipped
  - mocks in test runs only
  - validation and cycles, and YAML export and import
  - the workspace catalog, item detail and run access for steps
  - Schedules and deletion rules, and the trash
- `internal/server` `TestGraphFlows` runs graph Flows with real Deno nodes. It covers:
  - items through an If, a per-item Code node and a Merge, a skipped branch, and an Aggregate result
  - node records, and paging through a node's items
  - retries, the error output, continuing after a failure, and a failure that fails the run
  - pinned data in test runs only
  - an Approval that resumes on a new execution without running finished nodes again
  - one and two runs at a time, and 409 beyond that
  - versions, and an OpenFlow Flow converted to a graph that gives the same result, then restored
- `internal/modules/flows` `TestDateTime`, `TestExpressionHelpers`, `TestExpressionLimits` and `TestExprZone` cover expressions in graph Flows:
  - reading, changing, comparing and writing dates across time zones and summer time; formats; durations
  - paired items through `$()`, nodes that have not run, `$vars`, `$ifEmpty`, and `$secrets` refused
  - the array, call depth, data size and run time limits
- `internal/server` `TestGraphExpressions` runs a graph Flow whose expressions use paired items, dates in the Flow's time zone and `$vars` (with a secret left out), then reads the autocomplete context and previews expressions against the run.
- `web/tests/flows.mjs` builds a flow in the browser, covering:
  - inserting steps, typing a script, Action and loop steps, and expression inputs
  - grouping and collapsing, duplicating, deleting and moving steps, and a Markdown note
  - saving, a test run and a run with step states and results
  - YAML import and subflow expansion
  - the workspace inspector, Schedules and the phone layout
