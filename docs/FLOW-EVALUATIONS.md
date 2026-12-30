# Flow Evaluations

An evaluation is a dataset of test cases for a graph Flow: each case an input and the output expected. A run sends every case through the Flow, or through one of its AI Agent or LLM Call nodes, scores the outputs with checks, and keeps the scores with the Flow version it ran, so you can see whether a change helped. Evaluations are on a Builder Flow's **Evaluations** tab, after Executions; **New Evaluation** starts one, with its target, checks, pass mark, judge and **Allowed to Run** nodes.

**Artificial Intelligence → Evaluations** lists every evaluation of the workspace's Flows you may read, with its cases and how its last run went; **Open Flow** opens the Flow's builder.

## Targets

- **Whole Flow**: each case's input is the trigger's input, as when you test the Flow, and the output is the run's result.
- **An AI Agent or LLM Call node**: the case's input goes straight to a copy of the node, with the tools connected to it and their pinned data, without the rest of the Flow. This tests a prompt or a model on its own.

## Cases

**Add Case** adds one by hand (a name, the input as a JSON object, the expected output as any JSON, and notes), **Import** many from JSON or CSV, or **Add From an Execution**, which takes a finished execution's input as the case's input and its output as the expected output.

- JSON: a list of `{name, input, expected}`.
- CSV: a header row; the `name` column names the case, `expected` (or `expected.field` columns) give the expected output, and every other column is a field of the input. Cells that are JSON (numbers, `true`, objects) are read as JSON.

An evaluation has at most 500 cases, each at most 256 KB. Cases are kept encrypted. Archiving a case hides it; nothing is deleted.

## Checks

Each check scores a case from 0 to 1. **Field** is a dotted path into the output and the expected output (`reply`, `items.0.id`); empty means all of it.

| Check | Scores 1 when |
|---|---|
| Equals | the field equals the expected output's field |
| Contains | the field contains the expected text, ignoring case |
| Matches Regex | the field matches a regular expression |
| JSON Includes | the field includes the expected fields and values (lists and objects may have more) |
| Number Within | the field is within a tolerance of the expected number |
| Finished Within | the case's run took at most this many seconds |
| Custom Code | your own JavaScript says so, or gives a score from 0 to 1 |
| AI Judge | a model gives this score, from 0 to 1, against your rubric |

A case's score is its checks' mean, weighted by each check's weight (a weight of 0 counts as 1). It passes when its run finished and its score reaches the **pass mark** (80% unless you set it). A run's score is its cases' mean. An evaluation has at most 20 checks.

A **Custom Code** check is the body of a function with `output`, `expected` and `input` (the case's), `seconds` (how long it took), `state` (`done` or `failed`) and `error`. It returns `true` or `false`, a score from 0 to 1, or `{score, reason}`; the reason shows in the results. An AI Agent lists its `toolCalls`, so a script can score which tools it used. It runs inside Core as a [Code node's](flow-nodes/code.md) JavaScript does: no network, files or secrets, and ten seconds at most. A script that fails or gives no score scores 0, and the result says why.

```js
const used = output.toolCalls.map((c) => c.tool);
return { score: used.includes("search_docs") ? 1 : 0, reason: "Used " + used.join(", ") };
```

The AI Judge uses a model Credential of the workspace and a model you choose, `claude-haiku-5-5` by default with low effort. It sees the rubric, the case's input, the expected output and the output, and answers with a score and a reason, which the results show. Its calls count against the workspace's [AI usage limits](FLOWS-AI.md#usage-limits).

## Runs

**Run On** runs every case against the Flow's current version, or an earlier one you choose. While the editor has changes that are not saved, Developers can choose **Unsaved Changes** instead: the graph runs as it is in the editor, the saved version stays as it was, and the run is listed as "changes to v<version>" and left out of **Score by Version**. Cases run as test runs, four at a time and each for at most ten minutes, labelled "Evaluation: <evaluation> · <case>" in Executions. One run of an evaluation runs at a time. Progress shows as the cases finish, and **Cancel** stops the run; the cases done so far keep their results.

The [Agent Library](AGENT-LIBRARY.md#configurations)'s **Evaluate** runs an evaluation with an agent configuration's unsaved settings.

Evaluations make no changes unless you say so: nodes that change things are **skipped** and pass the items they get on unchanged, as disabled nodes do. Skipped are Run Action, Run Procedure, Start Runbook, Run Command on Server, Incident, Send Alert, Stack (except its Status operation), Run Flow, Coding Agent, HTTP Requests other than GET, HEAD and OPTIONS, Send Email, Write File, Database operations other than Select (a query may write), Object Storage operations other than List, Get and Presign, SSH, SFTP, Git, Redis, MongoDB, Oracle Database, Kafka, RabbitMQ and MQTT (they reach hosts outside WeManageIt, so they are skipped even for reading, and **Allowed to Run** cannot run them), and plugin nodes whose operation is not read-only; Approvals and Waits pass their items on without waiting. Search Inventory, Query Observe and Check Change Calendar run, as do all other nodes. An AI Agent's tools on those nodes, and MCP tools that are not read-only, are not run either; the agent is told the tool worked. **Allowed to Run** lists the nodes an evaluation runs anyway.

Each run keeps the version, its state, score, the cases passed, who started it, when, and what its AI calls cost (the Flow's own AI nodes and the judge). **Score by Version** charts each version's latest score; the results show each case's score, checks, output and execution, and **Compare With** puts another run's scores beside them.

Runs are coordinated by the Core that started them. A run whose Core stops is marked failed after five minutes.

## Who Can Do What

| Role | Can |
|---|---|
| Viewers | see evaluations, cases, runs and results |
| Operators | also start and cancel runs |
| Developers | also run unsaved changes, and create, edit and archive evaluations and cases |

Creating, saving, archiving and running an evaluation are audited as `flow.evaluation.create`, `flow.evaluation.update`, `flow.evaluation.archive` and `flow.evaluation.run`.

## API

| Method | Path | Does |
|---|---|---|
| `GET` | `/api/flows/{id}/evaluations` | A Flow's evaluations, with their last run. |
| `POST` | `/api/flows/{id}/evaluations` | Creates one. |
| `GET`, `PUT` | `/api/flows/{id}/evaluations/{evaluation}` | Reads or saves one. |
| `POST` | `/api/flows/{id}/evaluations/{evaluation}/archive` | Archives one. |
| `GET`, `POST` | `/api/flows/{id}/evaluations/{evaluation}/cases` | Lists or adds cases. |
| `POST` | `/api/flows/{id}/evaluations/{evaluation}/cases/import` | Adds many cases. |
| `POST` | `/api/flows/{id}/evaluations/{evaluation}/cases/from-run` | Adds a case from an execution. |
| `PUT` | `/api/flows/{id}/evaluations/{evaluation}/cases/{caseId}` | Saves a case. |
| `POST` | `/api/flows/{id}/evaluations/{evaluation}/cases/{caseId}/archive` | Archives a case. |
| `GET`, `POST` | `/api/flows/{id}/evaluations/{evaluation}/runs` | Lists runs, or starts one (`{version}`, the current one by default, or `{graph}`, an unsaved graph). |
| `GET` | `/api/flows/{id}/evaluation-runs/{run}` | A run with each case's results. |
| `POST` | `/api/flows/{id}/evaluation-runs/{run}/cancel` | Cancels a run. |

## Not Included Yet

- Scheduled evaluations, and alerts when a score drops.
- Evaluation panels in Observe.
