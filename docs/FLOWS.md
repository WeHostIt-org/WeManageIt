# Flows

A **Flow** is a workflow: inline scripts in any [Action runtime](ACTIONS.md#runtimes), saved Actions, other Flows, WeManageIt operations and integrations, with branches, loops, retries and failure handling. Each run is one execution that you can watch node by node or step by step. Flows live in [automation workspaces](WORKSPACES.md) next to Actions, Procedures and Schedules. Schedules, their own trigger nodes and Git webhooks can start them.

New to Flows? [Getting Started with Flows and the Builder](FLOWS-BUILDER.md) walks through building, testing and running one.

There are two kinds of Flow:

- A **Builder Flow** (`kind: graph`) is nodes joined by connections on a canvas, passing items along. **New Flow** makes one. See [Graph Flows](#graph-flows) and [The Flow Builder](#the-flow-builder).
- An **Outline Flow** (`kind: openflow`) is steps in a list, with loops and branches, stored in the [OpenFlow](https://www.windmill.dev/docs/openflow) format, so its definition can be exported and imported as JSON or YAML. This is not Windmill compatibility: WeManageIt runs the subset described here. **New Flow ▾ → Outline Flow** makes one, and an Outline Flow can be [converted to a Builder Flow](#converting-openflow-flows).

The sections up to [OpenFlow](#openflow) describe Outline Flows; [Graph Flows](#graph-flows) and the sections after it describe Builder Flows.

## Building an Outline Flow

Open **Automation → Flows** and choose **New Flow ▾ → Outline Flow**. The graph runs top-down, from **Inputs** to **Result**.

- **Adding steps:** the **+** between steps adds one. Inside loops and branches, each lane has its own **+**.
- **Editing a step:** selecting a step opens it on the right.
- **Selecting several steps:** Ctrl-, ⌘- or Shift-click. **Move up** and **Move down** reorder them within their list. **Duplicate** copies them with new IDs, nested steps included. **Delete** removes them. **Group** puts consecutive steps of one list in a named group that collapses to one row.
- **Notes:** **Add Note** adds a Markdown sticky note. On a wide canvas, notes can be dragged anywhere; on a narrow one they stack above the steps.
- **Subflows:** a subflow step has **Expand**, which shows the other Flow's steps inside the graph, and **Open**, which goes to it.

| Step | Does |
|---|---|
| Script | Runs inline code in any Action runtime: TypeScript on Deno, Bun or Node.js, Python, Go, Rust, PHP, C#, Java, Ruby, R, Bash, POSIX Shell, Perl, Lua, PowerShell, Nushell, SQL, DuckDB, Ansible, browser automation or a container image. Container runtimes need a server. Steps in different languages can follow each other. |
| Action | Runs the deployed version of an Action in the workspace. |
| Subflow | Runs another Flow of the workspace as one step. |
| For loop | Runs its steps once per item of a list, in order or in parallel (up to 16 at once). |
| While loop | Repeats its steps until one meets its stop condition, at most 1000 times. |
| Branch to one | Runs the first branch whose condition is true, or the default branch. |
| Branch to all | Runs every branch, in order or in parallel; the result lists their results. |
| Pass through | Returns the previous result. |
| Plugin step | Runs a step an installed plugin adds (plugin API 4), such as **Create an order**, for one of its connections. Its inputs are checked against the fields the plugin declares, and its result against the outputs it declares. It runs in the coordinator for the run's [owner](#who-a-run-acts-as), who must be an active instance administrator, and is recorded in Activity as `plugin.call`. See [Plugins: Flow steps](PLUGINS.md#flow-steps). |

A script step's `main` function takes its inputs and returns its result, as in an Action. Scripts use the same [dependencies](ACTIONS.md#dependencies), shared modules and run token as Actions.

## Inputs and Results

The **Inputs** tab defines the Flow's inputs (for a Builder Flow too, whose Start node outputs them as one item) with the same editor as Actions. Runs fill them through a generated form, Schedules and webhooks use their defaults, and callers send them as JSON.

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

## Step Options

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
- **Run** runs the saved version. The Flow must be saved first.

Both ask for the Flow's inputs, if it has any. For an Outline Flow, they open the run in the **Runs** tab: the graph shows each step's state, and loop steps show how many times they ran. Selecting a step shows its result, errors, attempts and its executions. A Builder Flow's test or run stays on the canvas and shows in the [Executions](#executions) drawer instead.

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

- **Builder:** the canvas. The node panel on the left lists the node types by group (Triggers, WeManageIt, Flow, Data, Core (HTTP Request, Database, Object Storage and Send Email), Files, AI and Plugins) and has a search box (**/** or **N** focuses it). Drag a node onto the canvas, or click it (or press Enter in the search) to add it after the selected node, connected. Dragging a connection onto empty canvas opens the panel to add and connect a node there. When the editor is narrow, the panel floats over the canvas and **Add Node** opens it.
- **Outline:** the nodes in run order, with branches indented under the output they hang from, and **Add Node** and **Delete**. It suits phones and reviews; on a phone a Flow opens here.
- **JSON:** the graph document. **Apply** checks its shape before replacing the Flow (saving checks it fully), **Discard Edits** goes back, and **Copy** copies it.

Beside the view switch, the toolbar has **Undo** and **Redo** and **Build with AI** ([AI in Flows](FLOWS-AI.md)), which are hidden below write access, the node count, and who else is editing ([Editing Together](#editing-together)). Below the views, **Export JSON** downloads the saved graph, **Save as Template** adds it to the workspace's template library, and **Test**, **Save** and **Run** are next to **Delete**.

On the canvas:

- **Connections** go from an output on a node's right to an input on another's left. If has True and False outputs, Switch one per rule plus Fallback, Merge one input per joined branch, and a node set to send errors to an output has an extra Error output. Connections into a trigger, from a node to itself, or that would make a loop are refused with the reason.
- **Groups** (**Group**, Ctrl+G) put a named frame around nodes. Dragging the frame moves them, double-clicking the name renames it, and the arrow collapses the group to one card. **Ungroup** is Ctrl+Shift+G.
- **Notes** (**Note**) are sticky notes in five colours. Double-click one to edit it, and drag its corner to resize it. Notes never run.
- **Tidy Up** (Shift+Alt+T) lays the Flow out left to right with ELK, keeping groups together.
- **Copy and paste** go through the clipboard as JSON, so they work between Flows and browser tabs. Pasted nodes get new IDs and names ("Merge 2") and keep the connections between them.
- **Undo and redo** keep 100 steps while the Flow is open; one drag is one step. While others edit with you, they undo only your own changes.
- **Selecting:** click a node, Ctrl-click to add one or take one out, Ctrl-drag or Shift-drag an area (Cmd on a Mac), or Ctrl+A for everything. Arrow keys move the selection, **D** disables or enables the selected nodes, and Delete removes them. Ctrl+D duplicates and Ctrl+X cuts.
- **Renaming and pinning:** F2 renames the selected node in place (Enter keeps the name, Esc cancels). Expressions that name the node by its old name are not rewritten. **P** pins the selected node's output from the run shown on the canvas, or unpins it.
- **Zoom:** the controls in the corner zoom out, to 100% and in, and **Fit** shows the whole Flow (1, 0, + and − on the keyboard). The overview map in the corner pans and zooms too.
- **Full Screen** (F, or the button in the corner) fills the screen with the Builder, with **Save** and **Exit Full Screen** in its toolbar. F, or the browser's own way out, goes back.
- **Node categories** in the panel fold: choose a category's name to hide or show its nodes. This browser remembers which are folded, and a search looks through all of them.
- After a test or run, each node shows its state and how many items it output, and each connection its item count. A pinned node has a pin badge.
- Selecting one node opens its details on the right (see [Node Details](#node-details)). Enter or a double-click opens them expanded; Shift+Enter runs the node. Ctrl+S saves.

#### Node Details

A node's details have three tabs, or three columns when expanded (**Expand**, Enter on the canvas; Esc goes back):

- **Input:** the items that reached the node in the run shown on the canvas, from its first input or any earlier node (**From**). A node with no run data opens on Settings instead.
- **Settings:** the node's name, a credential picker for each slot its type declares, its parameters, and **Node Settings**: **Run** (once for all items or once for each item, for node types that can do both), **On error** (stop the Flow, continue with the input items, or send the items to an Error output), **Retries** (0 to 10 here; the JSON allows up to 20), **Disabled**, **Notes** and **Delete Node**. Once the Flow has been saved, text and expression parameters preview their value for item 1 of the run as you type ("Item 1 → …", or the error). **fx** turns a number, switch or choice into an expression.
- **Output:** the items it sent out, per output (**True (1)**, **False (2)**), with its state, item counts and time in the header.

Items show as a **Schema** of fields (merged across the first 20 items, with a stepper through them), a **Table** (nested objects flattened, up to 12 columns), **JSON**, or, when they have files, **Files** (see [Binary Data](#binary-data)). The first 50 items show; **Load More** adds 150 at a time, up to 500. Drag an Input field onto a parameter to map it: into text and expressions it goes in at the cursor as `{{ $json.field }}` (or `{{ $("Node").item.json.field }}` for an earlier node); a number, switch or choice becomes that whole expression. Hovering a tab while dragging switches to it. With the keyboard, Enter on a field copies its expression.

**Pin Data**, on the Output of a node that has run, keeps the node's output (its first output, up to 10,000 items; pinned items always leave by that output) in the Flow's `pinData`, so test runs use it instead of running the node. **Edit** changes pinned items as JSON (a list of items; plain objects become each item's `json`), and **Unpin** removes them. Pinning is a change to the Flow, so it can be undone and needs saving; production runs ignore pinned data.

The run button in the header has two modes (the arrow beside it chooses):

- **Run This Node** (Shift+Enter) reuses the run shown on the canvas for the nodes before this one, and runs this node again with any node before it that changed since that run ([Changed Nodes](#changed-nodes)). With no run yet, or on a Flow never saved, it runs to here.
- **Run to Here** runs from the trigger through the nodes this one depends on, and this node, reusing nothing, asking for the Flow's inputs first if it has any.

Both are test runs (`POST /api/flows/test` with `destination`, and `reuse` for Run This Node) of the editor's version, and show on the canvas; they need write access. Credential pickers appear only for node types that declare credential slots. A node that failed also offers **Fix with AI** ([AI in Flows](FLOWS-AI.md)).

Press **?** on the canvas for every keyboard shortcut. Shortcuts work while the canvas has focus, never while you type in a field.

#### Changed Nodes

After a test run, the canvas marks what changed since:

- **Changed:** a node that is new, or whose type, parameters, credentials, settings, pinned data or incoming connections differ from the run's version. Renaming or moving a node is no change.
- **Stale:** a node after a changed one, whose result came from the old version. A tool connected to an AI Agent counts as before the agent, so a changed tool makes its agent stale.

The toolbar counts them ("3 nodes changed since run #12"). **Run Changed** runs those nodes again and reuses the run's results for the rest; pinned data still stands in for its node. It is a test run with `reuse` and `changedOnly: true`: the server works the nodes out again from the run's saved version, answers with them (`changed`, `stale`), and names them in the run's log.

#### Test Events and Test Chat

- **Webhook:** **Listen for Test Event** in the node's Settings (**Save and Listen** with unsaved changes) listens for two minutes. The card shows the test URL with **Copy**, a cURL line to send (with a placeholder for the token, never the token) and the time left; the node shows **Listening** on the canvas. The first request is pinned on the node and opens its Output; it starts no run, and the pin is a change to save or undo. **Stop Listening** ends it early ([Webhook test events](flow-nodes/webhook.md#test-events)).
- **Form:** **Open Test Form** opens the form at its test address in a new tab, and the first submission is pinned the same way ([Form test submissions](flow-nodes/form.md#test-submissions)).
- **Chat:** **Test Chat**, in the toolbar of a Flow with a Chat node, opens a chat beside the canvas. Messages go to the saved Flow as you, each one a test run that the canvas and the Executions drawer follow, and replies stream in. With unsaved changes, **Save and Send** saves first. **New Session** starts the agent's memory over ([Chat: Test Chat](flow-nodes/chat-trigger.md#test-chat)).

#### Builder Commands

Ctrl+K (⌘K on a Mac) while the Builder has focus opens **Builder Commands**; elsewhere Ctrl+K stays Global Search. Type to find:

- an action: Save, **Save with Note…** (a note kept with the version), Test Flow, Run Changed, Tidy Up, Undo, Redo, Build with AI, Test Chat, **Duplicate Flow** (saves a copy of the editor's version as "… (Copy)" and opens it), Import…, Export JSON, Rename Node, Pin Output and Keyboard Shortcuts;
- a node of the Flow, to go to it and open its details;
- a node type, to add it after the selected node.

Arrow keys move, Enter runs and Esc closes. The last row, **Search Everything**, hands what you typed to Global Search.

An Outline Flow's **Flow** tab has the same three views: **Builder** previews how it would convert, with any problems that stop it and the changes converting makes, **Outline** is the step editor described [above](#building-an-outline-flow), and **JSON** shows its OpenFlow document read-only. **Convert to Builder** (on a saved Flow without unsaved changes) saves the converted Flow as a new version, and **Versions → Restore** brings back the Outline version. If someone else saves the Flow you have open, it reloads; if you have unsaved changes, a banner offers **Load Their Version** instead.

#### Flow Settings and Versions

A Builder Flow's **Settings** tab has:

- **Automatic Runs:** who the Flow's own triggers act as ([Who a Run Acts As](#who-a-run-acts-as)), once it is saved.
- **Runs at once** (`settings.concurrency`, 1 to 100, empty is 10) and **Nodes at once** (`settings.parallelism`, 1 to 16, empty is 4); see [How a Graph Flow Runs](#how-a-graph-flow-runs).
- **When a Run Fails:** **Retry failed runs**, **Wait before the first retry**, **Retry from** and **Error Flow** ([Executions](#executions)).
- **Time saved per run**, for [Flow Insights](FLOW-INSIGHTS.md).

The Flow's time zone (`settings.timezone`, see [Expressions](#expressions)) has no field yet: set it in the **JSON** view.

The **Versions** tab, once the Flow is saved, lists every saved version of either kind, with who saved it. **Compare** opens a version against the current one ([Reviewing Changes](#reviewing-changes)), and **Restore** saves that version again as the newest one; restoring needs write access.

#### Editing Together

Everyone who opens the same saved Builder Flow edits it together. The toolbar shows who else is there ("Editing together", one initial each in their colour), and the canvas shows their pointers, the nodes they have selected, and "Ava is editing" under the node field they are typing in. People who can edit the Flow join: workspace Developers and administrators. Operators and Viewers keep the read-only view, which reloads when a version is saved.

- **How edits merge.** Each field of each node merges on its own: a parameter, a setting, the name, the position. Edits to different fields or nodes are all kept. If two people change the same field at the same moment, the later change wins. Deleting a node wins over editing it. A connection to a node someone deleted is dropped. Two nodes given the same name stay unique: the one added later becomes "Name 2", because expressions find nodes by name. Two connections that together would make a loop: the later one is dropped, and its author sees why. While others are in the room, new node IDs get a short suffix, so two people adding the same node make two nodes.
- **Undo and Redo** undo only your own changes.
- **Saving.** The shared draft lives while anyone has the Flow open. Anyone can save it; the others see "Ava saved version 8." and their draft is clean too. A version saved from elsewhere (a restore, the API) loads into the room when nobody has unsaved changes; otherwise a banner offers **Load Saved Version** or **Keep Draft**. When the last person leaves, unsaved changes go with them. Moving the Flow to the trash tells everyone in the room.
- **Offline.** If the connection drops, the toolbar says "Offline: editing on your own"; your edits stay and you can still save them.

Co-editing uses Core's `wmi.collab.v1` WebSocket (`GET /api/flows/{id}/collaborate`), the one Actions use. Core relays Yjs updates and presence without reading them; saved versions still go through `PUT /api/flows/{id}` and its version check.

#### Reviewing Changes

**Review Changes**, next to Save while a Builder Flow has unsaved changes, draws the draft against the saved version. **Versions → Compare** draws a saved version against the current one; the pickers choose any two. Both use one read-only canvas: added nodes and connections are green, removed ones red and dashed where they were, changed nodes amber, and nodes that only moved get a dashed outline. Nodes match by ID, so a renamed node counts as changed. The list beside the canvas has every change; choosing a node shows its field-by-field diff (parameters, credentials by name, settings, name, type version), with long values as a line diff. Flow settings, inputs, notes, groups and pinned data are listed under **Flow Changes**. **Previous Change** and **Next Change** (or **[** and **]**) step through the list. Compare also offers **Restore Version N** (with write access). **Compare** is for Builder Flows; an Outline version in a Builder Flow's history (from before it was converted) is compared as JSON.

### How a Graph Flow Runs

**Items.** Nodes pass items along their connections. An item is `{json, binary, pairedItem}`: a JSON object, references to files in the [binary data store](#binary-data), and the input items it came from. What a script or Action returns becomes items: an object is one item, a list of objects one item each, and anything else one item `{result: value}`. A node outputs at most 10,000 items on each output, an item is at most 1 MiB, and a run's items are at most 64 MiB in all; the bytes of their files do not count towards these sizes, only the references.

**Scheduling.** A node runs once every connection into it has finished. Nodes that are ready run at once, up to `settings.parallelism` (default 4, at most 16). A node no items reach is skipped, and so are the nodes after it. A Merge in first-to-arrive mode runs as soon as one input has items. The run's result is the output of the node that finished last among those with no connections out.

**Node settings.** Each node can:

- run once for all its items, or once per item (`mode: perItem`), up to `itemParallelism` items at a time
- retry (`retry: {attempts, seconds, multiplier}`: up to 20 more tries, waiting up to an hour, the wait multiplied by up to 10 after each) and time out (`timeout`, in seconds, at most 24 hours)
- on error, stop the run (the default), continue with its input items, or send the failure to its `error` output (`onError: stop | continue | errorOutput`)
- be skipped by a condition (`skipIf`), or be disabled and pass its items on
- output an empty item when it outputs nothing (`alwaysOutputData`), or run for its first item only (`executeOnce`)
- choose a worker tag and priority (−100 to 100) for its child executions
- keep notes (`notes`)

**Size.** A graph has at most 500 nodes and 2,000 connections, and its document is at most 4 MiB. Node names are 1 to 80 characters and unique in the Flow (expressions find nodes by name); node IDs are lower-case letters, digits and underscores, starting with a letter.

**Expressions.** Parameters take `{{ }}` expressions in JavaScript, such as `{{ $json.customer.email }}` or `Due {{ $now.plus({days: 7}).toFormat("d MMMM") }}`. See [Expressions](#expressions) below.

**Nodes.** `GET /api/flows/node-types` lists them:

| Node | Does |
|---|---|
| Start | Where a run begins, with the Flow's inputs as its item. |
| On Failure | Runs when the run fails, with `{error: {message, node}}`. |
| Code | Runs a script in any Action runtime, in the sandbox, as a child execution. |
| Run Action | Runs an Action of the workspace with inputs. An Action that makes changes asks for an Approval on every run. |
| Run Flow | Runs another Flow, of either kind, inside this run. |
| Plugin Step | Runs a plugin's Flow step. |
| If | Sends each item to its `true` or `false` output. |
| Switch | Sends each item to the first rule it matches (or to every matching one), with a fallback. |
| Merge | Joins 2 to 10 inputs: append, combine by position, combine by a key (inner, left or outer), all combinations, choose one input, or the first to arrive. |
| Split Out | Turns a list into one item per entry. |
| Aggregate | Gathers every item into one, as a list under a field. |
| Wait | Waits for a time, until a date or for a webhook, up to 30 days. |
| Wait for Approval | Waits for someone to approve, as an OpenFlow approval step does; each item gets the response as `approval`. |
| No Operation | Passes its items on. |
| HTTP Request | Calls any HTTP API, with a Credential or none. |
| Database | Runs SQL on a PostgreSQL, MySQL, MariaDB or SQL Server Connection Resource, with values bound as parameters; rows become items. |
| Object Storage | Lists, reads, writes, copies and deletes objects in an S3 bucket (a Connection Resource or an S3 backup repository), and makes presigned URLs. |
| Send Email | Sends an email for each item through an SMTP server Connection Resource. |
| Oracle Database | Runs SQL or PL/SQL on an Oracle Database Connection Resource, with values bound as parameters. |
| MongoDB | Finds, inserts, updates and deletes documents in a MongoDB collection, and runs aggregation pipelines. |
| Redis | Gets, sets, deletes and increments keys of a Redis or Valkey server, lists keys, and publishes messages. |
| Kafka | Sends each item as a record to a Kafka topic, with a key and headers. |
| RabbitMQ | Publishes each item as a message to a RabbitMQ or other AMQP 0-9-1 exchange, with publisher confirms. |
| MQTT | Publishes each item as a message to an MQTT topic. |

The WeManageIt nodes (Procedures, Stacks, commands on Servers, incidents, alerts, Runbooks, the change calendar, Observe and Inventory) and the WeManageIt Event trigger are in [Flows: WeManageIt Nodes](FLOWS-WMI-NODES.md). Infrastructure nodes ask for an Approval on every run.

Nodes name credentials by slot (`credentials: {slot: id}`). Credentials v2 resolves them, and their values are masked in records and logs. Database, Object Storage, Send Email, Redis, MongoDB, Oracle Database, Kafka, RabbitMQ and MQTT take a Connection Resource of their type (`postgresql`, `mysql`, `mssql`, `s3`, `smtp`, `redis`, `mongodb`, `oracledb`, `kafka`, `amqp` or `mqtt`) in their slot instead of a Credential: Core opens it as whoever the run acts as, who needs use access to it, and its secrets reach only Core's own driver. See [Flow Nodes](flow-nodes/README.md).

**Runs.** Each node's run is recorded with:

- its state: `succeeded`, `failed`, `skipped`, `pinned`, `continued` or `waiting`
- its timing and attempts
- its child executions
- its item counts on each input and output

`GET /api/flow-runs/{job}/nodes/{path}` pages through a node's items, with secrets masked. A run waiting for an approval resumes on a new execution and keeps the outputs of finished nodes. Restarting from a node keeps the outputs of every node not downstream of it.

**Pinned data.** `pinData` maps a node's ID to items the node outputs instead of running. It applies to test runs only.

**Concurrency.** A graph Flow allows up to `settings.concurrency` runs at once (default 10, at most 100). Starting another while that many are running is refused with 409. Schedules still run a Flow one at a time, and test runs don't count.

#### Listener Triggers

Some triggers keep a connection open and start a run for each message: [Postgres Trigger](flow-nodes/postgres-trigger.md), [Redis Trigger](flow-nodes/redis-trigger.md), [Kafka Trigger](flow-nodes/kafka-trigger.md), [RabbitMQ Trigger](flow-nodes/rabbitmq-trigger.md) and [MQTT Trigger](flow-nodes/mqtt-trigger.md). Once a Flow with one is saved, the active Core connects within a few seconds, and an edit to the trigger node, its resource or who saved the Flow reconnects it; other edits take effect on the next message. Removing or disabling the node, or deleting the Flow, closes the connection.

- **Who connects.** The listener connects as whoever last saved the Flow, with the node's Connection Resource, which they need use access to, and starts runs as them, as other triggers do. Each connection's use of the resource is audited once, as `credential.use`, and each run writes `flow.run.start`.
- **Back-pressure.** A listener takes a message only when the Flow can run it: while all of its run slots (**Concurrency**) are taken, it waits, and the broker keeps the message. It starts at most 20 runs a second.
- **Delivery.** Where the broker supports it, a message is acknowledged or committed only once its run is queued, so none is lost, though one may start two runs if Core stops in between. Each trigger's page says how its broker delivers.
- **Reconnecting.** A failed connection is opened again after a pause that doubles from one second to five minutes, and resets once a connection stays up for a minute. A Core runs at most 200 listeners; past that, the others wait.
- **State.** `GET /api/flows/{id}/nodes/{node}/listener`, for whoever may edit the Flow, gives the listener's `status` (`connecting`, `connected`, `retrying` or `stopped`), its last `error`, how many `messages` started runs, and when it connected and last took a message. Failures are also written to Core's log.
- **Test runs.** A test run from the Builder does not wait for a message; it gives the trigger one empty item. Pin a sample message on the trigger to test the nodes after it.

**Versions.** Every save of either kind keeps a version. `GET /api/flows/{id}/versions` lists them, and restoring one saves it as a new version.

### Executions

The Builder's **Executions** drawer sits under the canvas, collapsed to a bar naming the latest run until it is opened (the E key toggles it). A Builder Flow's **Executions** tab shows the same view across the page, with the run drawn on a read-only canvas, and lists the Schedules that run the Flow. **Latest** follows each new run as it starts; picking a run stops following.

Each run is listed as **#N** and how it started (**Test**, **Run**, **Called**, **Restart**, **Retry**, **Error Flow** or **Trigger**), with its state and time. The number is the run's execution number, from one sequence for the whole instance, so one Flow's run numbers have gaps. The run's header names who it ran as, when it started and the version it ran, and has **Copy to Editor**, **Retry**, **Open in Executions** and, while it is going, **Cancel**.

- **Timeline.** One row per node in the order it ran, on a shared time axis, with its state, time and item counts. Bars grow while the run is live. Sub-Flow nodes fold out to their own nodes. A retried or restarted run marks the results it kept from the earlier run as **kept**, with no bar. Clicking a row selects the node on the canvas and shows its items, input or output, on each handle; double-clicking opens node details.
- **Search.** The search box looks through the saved, masked outputs and errors of the Flow's runs in the last 30 days (**Search Older Runs** goes further), from 3 characters. `field:value` matches a field of the items exactly, such as `host:staff01`. Each run found shows where it matched. The state filter (**All**, **Failed**, **Running**, **Waiting**) narrows the list, and **Load More** shows the next 50. `GET /api/flows/{id}/runs` takes `q` (3 to 200 characters), `older`, `state` and `before` (a run number, for the next 50). One search runs at a time per user (another gets 429), and a search that takes more than 15 seconds stops with 504: search for something more specific.
- **Copy to Editor** pins a past run's items in the editor, on the trigger only (the default), on every node that succeeded, or on chosen nodes, so the next test starts from the same data. It copies the items' JSON, not their files. Nodes missing from the editor's version, nodes with several outputs and nodes that gave more than 10,000 items are left out. It can be undone, and nothing is saved until the Flow is. It needs write access.
- **Retry** runs a finished run (not a test) again from a node chosen under **Run again from**, with **Retry From Here**; earlier nodes keep its results. It needs run access. **Open in Executions** opens the run on the Executions page, whose **Nodes** tab shows the same timeline and links back with **Open in Builder** (`#Flows?flow=<id>&run=<job>`).

**Insights.** The Flows list sums up production runs, failures, run time and time saved, and each Flow can set its **Time saved per run** in Settings; see [Flow Insights](FLOW-INSIGHTS.md).

**When a run fails.** In Settings:

- **Retry failed runs** (`settings.retry`: `attempts` 1 to 5, `minutes` 1, 5, 15 or 60, `from` `node` or `start`) retries a failed run automatically, from the failed node by default. The wait doubles after each retry, up to 6 hours. Test runs, cancelled runs and runs that failed at an Approval (rejected or expired) are not retried. The failed run shows when its retry starts, with **Cancel Retry** (`POST /api/flow-runs/{job}/cancel-retry`). Retries list under the run they retry.
- **Error Flow** (`settings.errorFlow`) is another Flow of the workspace, started once when a run fails for good: after its last retry, or straight away without retries. It runs as the failed run's owner, who must still be able to run it (see [Who a Run Acts As](#who-a-run-acts-as)), with `{execution: {id, number, url, state, error, node, nodeName, attempt, startedAt, finishedAt, retryOf}, flow: {id, name, version}}` as its input; the error is masked. An Error Flow's own failures don't start another. The failed run links to the Error Flow's run (**Open Its Run**), and that run back (**Open the Failed Run**).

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
- **Largest File (MiB)** and **Files One Run May Write (MiB)**: the limits below.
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

- `GET /api/flow-runs/{job}/files/{file}` serves a file a run's items carry, and `GET /api/flows/{id}/pinned-files/{file}` one in a Flow's pinned data. Each serves only files that run or Flow refers to; any other ID gets 404. They follow the Flow's [permissions](#permissions): anyone who can read the Flow can download its runs' and pinned files (a test run of an unsaved definition, the person who started it), and uploading a pinned file needs write access. Testing a store, like the rest of **Settings → Flows**, is for instance administrators.
- A file is a download by default: `Content-Disposition: attachment`, sent as `application/octet-stream`, with the stored type in `X-WMI-Content-Type`.
- `?inline=1` shows a preview, for the types that have one. Images, audio and video keep their type, and PDF is `application/pdf`. Text, including SVG and HTML, is always `text/plain; charset=utf-8`, so it never renders. Other types are still downloads.
- Every file is sent with `X-Content-Type-Options: nosniff` and a `Content-Security-Policy` that sandboxes it (for PDF, one that lets nothing but the PDF itself load), so a file never runs with WeManageIt's origin.
- Nodes read only files of the run's own workspace. A reference copied into pinned data or an item from another workspace gives nothing: the Flow does not keep that file, and a node that reads it fails with *the file "x" is not in the binary data store*.

### Graph Node Reference

Each core node has a page of its own in [Flow Nodes](flow-nodes/README.md): its parameters, the items it takes and gives, examples, and the limits it enforces. The AI nodes (AI Agent, LLM Call, MCP Client and the Chat trigger), their providers and usage limits are described in [AI in Flows](FLOWS-AI.md), and the RAG nodes and vector stores in [Retrieval in Flows](FLOWS-RAG.md). The index lists every node with its type and group. Each node type's `docs` field in `GET /api/flows/node-types` names its page.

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

**Preview and autocomplete.** In node details, an expression parameter previews its value for the first item of the run shown on the canvas, through the evaluate route below. The editor has no autocomplete yet; three routes serve it for tools and later editors:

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
- Approvals become Wait for Approval nodes, sleeps become Wait nodes, and the failure handler becomes an On Failure trigger.
- Plugin steps become Plugin Step nodes.

These stop a Flow converting, and it stays OpenFlow:

- while loops
- stop conditions
- early return
- loops inside loops
- skip conditions on loops and branches
- a conditional branch with more than 9 branches (plus its default), or parallel branches with more than 10, since a Merge joins at most 10 inputs

Caching (`cache_ttl`), deleting results after use (`delete_after_use`) and resume links (`resume_urls`) are not carried over, and a loop's or branch's retries, timeout and continue on error apply to each of its steps instead; the conversion lists these as warnings.

Known differences:

- Inside a converted loop, a branch step's result reads the whole loop's results.
- OpenFlow subflow steps cannot run graph Flows; a graph's Run Flow node runs either kind.
- Exporting as OpenFlow (`/openflow`) is for OpenFlow Flows only; `GET /api/flows/{id}/graph` exports a graph.

## Permissions

Flows follow the [workspace roles](WORKSPACES.md#who-can-do-what), raised or lowered by [folder and item permissions](WORKSPACES.md#folder-and-item-permissions). Instance administrators can do everything.

| | Viewers (read) | Operators (run) | Developers and workspace admins (write) |
|---|---|---|---|
| See the Flow in **Flows**, open it in the Builder, Outline and JSON, export it, list and read its versions | Read-only | Read-only | Yes |
| Executions: list and search runs, open one, its node items (masked), its files and pinned files, the live stream and the expression context | Yes | Yes | Yes |
| Run and call it, cancel a run, retry from a node, cancel an automatic retry | No | Yes | Yes |
| Create, save, delete (to the trash), restore a version, convert, pin data and upload pinned files, **Copy to Editor**, test (with **Run This Node**, **Run to Here** and **Run Changed**), listen for a Webhook or Form test event, preview expressions, edit together ([Editing Together](#editing-together)) | No | No | Yes |

- **Catalogs:** the node types, expression helpers and step languages are open to anyone in a workspace.
- **Insights, Schedules and HTTP routes:** anyone in a workspace sees the [Insights](FLOW-INSIGHTS.md) of the Flows they may read, and the Schedules and routes of their workspaces. **Schedules** and **HTTP Routes** show in the sidebar for them, read-only below Developer.
- **MCP:** anyone in a workspace may use [this WeManageIt's MCP server](MCP.md#workspace-members), with a run tool for each Flow they may run and `get_run`; Viewers get no run tools.
- **Settings → Flows** (the instance's Binary Data store and limits, and the private hosts HTTP Request nodes may call; `/api/flows/settings`) stays with instance administrators.
- **Test runs:** a test of a saved Flow belongs to that Flow. A test of an unsaved definition can be read and cancelled by the person who started it.
- **In the app:** **Flows** shows in the sidebar for everyone in a workspace, listing the Flows they may read, each with its access (**Edit**, **Run** or **View**). Below write access the Builder is read-only: the chip under the name says **Read Only · You can run this Flow** (or **view**), and the node panel, dragging, connecting, pinning, **Save** and **Test** are hidden. Node details still show their Input and Output. **New Flow** shows only to people who can create in the chosen workspace.
- **Operators** may cancel and retry any run of a Flow they can run, not only their own, as with Actions.

`GET /api/flows` and `GET /api/flows/{id}` return `access` (`read`, `run` or `write`) for the caller.

### Who a Run Acts As

Every run has an **owner**, and it acts with the owner's rights, never more:

| Run started by | Owner |
|---|---|
| **Run**, **Call**, **Test**, **Retry** from a node | The person who started it |
| Resume after an Approval or Wait, an automatic retry, the Error Flow | The original run's owner |
| The Flow's own triggers: Schedule, Webhook and Form nodes, WeManageIt Event | Whoever last saved the Flow, shown under **Settings → Automatic Runs** |
| A [Schedule](SCHEDULES.md) or [HTTP route](HTTP-ROUTES.md) of the Flow | Whoever last saved the Schedule or route |

- **The owner needs run access** to the Flow (an active instance administrator, or run access as above) when the run starts and again whenever it continues: a resume, a retry or the Error Flow, which needs run access to the Error Flow too. If the owner has lost access, the run stops (a waiting run is cancelled) and the audit log records `flow.run.blocked` with why. A Webhook or Form whose Flow's saver lost access answers 503, and a Schedule node's occurrence is recorded as **Blocked**; saving the Flow again makes the saver its owner. Schedules and HTTP routes saved apart from the Flow behave the same way: saving them again changes their owner.
- **Raised for one Flow only.** A run owned by someone who is not an administrator is queued with the delegation `flow:<id>:execute`, which Jobs checks again before every execution, so its steps stop as soon as the owner loses access.
- **Inside the run**, the owner's own rights apply:
  - WeManageIt infrastructure nodes (Procedures, Stacks, commands on Servers, incidents, alerts, Runbooks …) call Core as the owner, with the owner's role and resource permissions, and ask for an Approval as configured ([WeManageIt nodes](FLOWS-WMI-NODES.md)).
  - Credentials need the owner's use access ([Credentials](CREDENTIALS.md)).
  - **Run Action** needs run access to the Action, and **Run Flow** (and OpenFlow subflow steps) run access to the sub-Flow.
  - Code nodes are sandboxed for owners who are not administrators, and `$vars` holds only the Shared Values the workspace lists.
- **Reviewed code.** A run owned by an administrator still refuses to start when someone who is not an administrator last saved the code it runs ([Security 15](security/15-workspace-authorization.md)).
- **Schedules and HTTP routes** run as their owner, raised for their one Flow or Action like any other run. Workspace Developers and admins create and change them for the Flows they can edit; everyone in the workspace sees them ([Schedules](SCHEDULES.md#who-can-schedule), [HTTP Routes](HTTP-ROUTES.md#who-can-add-routes)). Schedules of Procedures and static-file routes stay with administrators.

### Audit

Besides saves, deletes, conversions, restores, manual runs (`job.queued`), restarts, cancels and WeManageIt node operations, the audit log records:

- `flow.test`: a test run
- `flow.run.start`: a run that started without a request, with what started it (a trigger node, `resume`, `retry` or `errorFlow`)
- `flow.run.blocked`: a run that could not start or continue, with why
- `flow.node.listen`: listening for a Webhook or Form node's test event
- `flow.chat.test`: a Test Chat message
- `credential.use`: a node run's use of a Credential or Connection Resource, once per node run
- `flow.node.database.<operation>`, `flow.node.storage.<operation>` and `flow.node.email.send`: a Database, Object Storage or Send Email node run that changed something (Object Storage on a backup repository: every run)
- `flow.settings.update`: Flow Settings saved

Requests refused for lack of access (403) reach the audit log through authorization, as every refused request does.

## Inside a Tenant

A [tenant](TENANTS.md) has Flows of its own under **Flows** in its sidebar; the platform's are never shown there, and the platform never shows a tenant's. Owners, Admins, Operators and people with a custom role that has **Flows: Write and Run** make, change and run them. Everyone else in the tenant reads them and their runs.

A run acts as the member who pressed **Run**, or, for a schedule, a webhook or an Error Flow, as whoever last saved the Flow. Every call it makes is checked as if that member had made it. When the member leaves the tenant, loses the role or the platform withholds the page, their automatic runs stop until someone else saves the Flow. While the tenant is suspended its schedules and webhooks still run, but a step that would change something in WeManageIt is refused. An archived tenant's Flows run nothing.

**Nodes.** A tenant's Flows are made of nodes in the Builder. These are offered:

- the triggers Start, Schedule and Webhook;
- the nodes that branch, loop, wait and reshape data, Run Flow, and [Code](flow-nodes/code.md) in JavaScript, which runs in Core's own sandbox without files, processes or the network;
- [HTTP Request](flow-nodes/http-request.md), [Incident](flow-nodes/incident.md), [Page On-Call](flow-nodes/page-on-call.md) and [Stack or Container](flow-nodes/stack-or-container.md).

Anything that runs a program, opens a Credential, holds a file, or reaches the platform's Servers, AI providers, plugins or approvals is not there: Actions, Procedures, Outline Flows, other languages, templates, insights and evaluations stay the platform's. A Flow that holds such a node is refused when it is saved, tested and restored, and again when it runs.

**Webhooks.** A Webhook node answers at an address of the tenant's own, `/r/t/<tenant>/<path>`, shown on the node once the Flow is saved. It takes signed requests, or anyone's with **No authentication**. **Make Signing Secret** shows the secret once; until there is one, requests are refused. Sign them as [HTTP Routes](HTTP-ROUTES.md) describes.

**Requests.** HTTP Request reaches public addresses only, whatever the platform's own Flows may reach, and only the hosts the platform lets the tenant reach. A header may name one of the tenant's **Secrets**, as in `Bearer ${secret:API_TOKEN}`. The URL must then start with `https://` and a host that is written out, and a redirect to another host is refused. The secret's value is hidden in the run's data.

**When a run fails,** the member it acts as gets a notification, at most one an hour for each Flow. An Error Flow of the tenant can do more.

## API

| Route | Does |
|---|---|
| `GET/POST /api/flows`, `GET/PUT/DELETE /api/flows/{id}` | Flows, versioned. Saving checks the definition and resolves its references (400 lists every problem); deleting moves to the trash and removes its Schedule nodes' Schedules, and is refused while other Schedules run the Flow. |
| `POST /api/flows/{id}/run` | Runs the saved version (202). |
| `POST /api/flows/test` | Runs a definition without saving it (202). A graph test can stop at a node (`destination`) and reuse an earlier run of the same Flow for the nodes before it (`reuse`); with `reuse`, `changedOnly: true` runs only the nodes changed since that run and the ones after them ([Changed Nodes](#changed-nodes)). The answer names them in `changed` and `stale`. |
| `POST/GET /api/flows/{id}/nodes/{node}/listen` | Listens for a Webhook or Form node's test event, and reads what arrived ([Test Events and Test Chat](#test-events-and-test-chat)). |
| `GET /api/flows/{id}/nodes/{node}/listener` | A saved listener trigger's state: `status`, `error`, `messages`, `connectedAt`, `lastMessageAt` ([Listener Triggers](#listener-triggers)). Needs edit access. |
| `POST /api/flows/{id}/nodes/{node}/test-chat` | Sends a Test Chat message to the saved Flow's Chat node as you: `{message, sessionId}`, answered as a stream of events that starts with `run {jobId}` ([Chat](flow-nodes/chat-trigger.md#test-chat)). Needs run access. |
| `POST /api/flows/{id}/call` | Runs and waits up to 300 seconds for the result or early result. |
| `GET /api/flows/{id}/runs`, `GET /api/flow-runs/{job}` | Runs, and one run with its steps, its state (`waiting` while it waits for an approval) and `currentJob`. |
| `POST /api/flow-runs/{job}/cancel` | Cancels a run, waiting or running. |
| `POST /api/flow-runs/{job}/restart` | Runs a finished run again from a step or node (`{from, latest}`), keeping the earlier results. |
| `POST /api/flow-runs/{job}/cancel-retry` | Cancels a failed run's waiting automatic retry. |
| `GET /api/flows/{id}/collaborate` | The co-editing WebSocket ([Editing Together](#editing-together)); write access. |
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
| `GET/POST /api/flow-templates`, `GET/PUT /api/flow-templates/{id}` | The built-in templates (IDs start `builtin:`, read-only) and the workspace's library (`workspaceId`, `archived=true` to include archived ones). Saving bumps the version; names are unique in a workspace. |
| `POST /api/flow-templates/{id}/archive`, `POST /api/flow-templates/{id}/restore` | Archives or restores a library template (409 when restoring would clash with a name). A template a plugin shipped has `plugin` set and arrives archived. |
| `POST /api/flows/import/n8n` | Converts an exported n8n workflow (`text`, up to 2 MB) to a graph with a report. Nothing is saved or run. |

Who may call each route is in [Permissions](#permissions). Workspace members read templates; the workspace's developers and admins create, change, archive and restore them, and import from n8n.

## Import From n8n

The importer reads workflows exported from n8n and builds a Builder Flow: nodes, their settings (retries, on error, notes, always output data, execute once), connections and sticky notes. Expressions keep their `{{ }}` form; the expressions Flows don't support are listed as warnings. Credentials are never imported, only listed as slots to fill.

| n8n node | Becomes |
|---|---|
| Manual Trigger, Execute Workflow Trigger | Start |
| Schedule Trigger, Cron, Interval | [Schedule](flow-nodes/schedule.md), in the workflow's time zone (UTC, with a note, when it has none). A seconds interval becomes every minute; a rule beyond the first gets a note to add another Schedule node |
| Error Trigger | On Failure |
| Webhook | Webhook (token auth; the URL changes) |
| Form Trigger | Form |
| If, Filter, Switch, Merge | If, Filter, Switch, Merge |
| Set (Edit Fields) | Edit Fields |
| Code, Function, Function Item | Code (Python runs as `python3`) |
| HTTP Request | HTTP Request (choose a Credential) |
| Wait, No Operation, Respond to Webhook | Wait, No Operation, Respond to Webhook |
| Split in Batches (Loop Over Items) | Loop Over Items (outputs reordered to match; the edge back goes to its `back` input) |
| Split Out, Aggregate, Sort, Limit, Remove Duplicates, Summarize | The node of the same name |
| Date & Time, Crypto, Stop and Error | The node of the same name |
| XML, Markdown | XML, Markdown (n8n's defaults kept: merged attributes, untrimmed text) |
| HTML (Extract HTML Content, Convert to HTML Table), HTML Extract | HTML; Generate HTML Template is not converted |
| JWT, TOTP | JWT, TOTP (choose a JWT Key or TOTP Secret Credential) |
| Compare Datasets | Compare Datasets, with its four outputs in n8n's order |
| Execute Workflow | Run Flow (choose the Flow) |
| SSH | SSH (Execute Command) or SFTP (Download and Upload a file); set the host and choose an SSH Credential |
| FTP | SFTP, with a note when the n8n node used FTP; set the host and choose an SSH Credential |
| Git | Git: Clone, Pull and Fetch become Clone or Pull; Add, Commit and Push become Commit and Push; other operations are not converted |

Every other node, including AI and community nodes and app integrations, is kept as a disabled **No Operation** placeholder that keeps its name, position and connections, and the report marks it **Not converted** with the reason. The file may be up to 2 MB. Core's own integrations can add conversions in Go with `flows.RegisterN8nImport`; plugins can't add conversions yet.

## Not Included

- Durable workflows written as code: write them as [workflow Actions](ACTIONS.md#durable-workflows) instead.
- Running a Flow as a step of a Procedure.
- Expression autocomplete in the Builder; the [routes](#expressions) exist, the editor does not use them yet.
- A field for the Flow's time zone; set `settings.timezone` in the JSON view.
- Merging two people's typing in the same field: the later change wins ([Editing Together](#editing-together)).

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
- `internal/server` `TestFlowPermissions` sends every Flow operation in the API catalog as an instance administrator, a workspace admin, a Developer, an Operator, a Viewer, another workspace's Developer and someone in no workspace, and fails when an operation has no expected result. It also covers the list and `access` per role, a restricted folder, an Operator's run resuming after an Approval as the Operator, a run stopped with `flow.run.blocked` when its owner lost access while it waited, Run Flow refusing a sub-Flow the owner may not run, and a Developer's Webhook running as them until they lose access.
- `internal/server` `TestFlowScheduleNodes` covers Schedule nodes and workspace access to Schedules, HTTP routes, Insights and MCP: saving registers the node's Schedule owned by the Flow (409 on changing it directly), a disabled node and a past end date turn it off, a due occurrence runs the Flow from the node as its saver with the Schedule item, a saver who lost access gets a Blocked occurrence and `flow.run.blocked`, Developers schedule and route only Flows they can edit (never Procedures or static files), a Developer's route runs as them until they lose access, members see only their workspace's Schedules, routes and Insights, MCP gives Viewers no run tools, and removing the node or deleting the Flow removes its Schedule. `internal/modules/flows` tests cover the node's rules, check, end date, item and the n8n schedule conversions.
- `web/src/modules/flows/access.test.ts` covers what the editor shows for each access level.
- `web/tests/flows.mjs` builds a flow in the browser, covering:
  - inserting steps, typing a script, Action and loop steps, and expression inputs
  - grouping and collapsing, duplicating, deleting and moving steps, and a Markdown note
  - saving, a test run and a run with step states and results
  - YAML import and subflow expansion
  - the workspace inspector, Schedules and the phone layout
- `internal/server` `TestFlowCoediting` covers the co-editing room: who may join, and the saved and deleted announcements.
- `web/src/modules/flows/builder` unit tests cover graph edits, undo and the clipboard (`graph.test.ts`), item schemas and field expressions (`items.test.ts`), merging edits from two and three browsers (`coedit.test.ts`) and version diffs (`diff.test.ts`).
- Browser tests (`npm run test:builder`, `test:node-details`, `test:executions-v2` and `test:coediting`) build a Flow on the canvas, map fields, pin data, run one node and run to a node, follow runs in the Executions drawer, search them, copy a run to the editor, wait for and cancel an automatic retry with the Error Flow starting instead, open the Run Inspector's Nodes tab, and edit one Flow from two browsers.
