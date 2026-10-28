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
- **Limits:** Flows and Procedures each have up to four coordinators at a time, outside the worker limit. One run of a saved Flow runs at a time, as with Actions. Test runs don't count against that.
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

## API

| Route | Does |
|---|---|
| `GET/POST /api/flows`, `GET/PUT/DELETE /api/flows/{id}` | Flows, versioned. Saving checks the definition and resolves its references (400 lists every problem); deleting moves to the trash, and is refused while Schedules run the flow. |
| `POST /api/flows/{id}/run` | Runs the saved version (202). |
| `POST /api/flows/test` | Runs a definition without saving it (202). |
| `POST /api/flows/{id}/call` | Runs and waits up to 300 seconds for the result or early result. |
| `GET /api/flows/{id}/runs`, `GET /api/flow-runs/{job}` | Runs, and one run with its steps, its state (`waiting` while it waits for an approval) and `currentJob`. |
| `POST /api/flow-runs/{job}/cancel` | Cancels a run, waiting or running. |
| `GET /api/flow-runs/{job}/events` | Server-sent events of the run's output and steps ([HTTP routes](HTTP-ROUTES.md#streaming)). |
| `POST /api/flows/check` | Lists a definition's problems. |
| `GET /api/flows/{id}/openflow?format=yaml`, `POST /api/flows/openflow` | Export and import. |
| `GET /api/flows/languages` | OpenFlow languages and their runtimes. |

Flows are administrator-only, like Actions; their runs act as the administrator who started them. Workspace members read Flows, their runs and steps through the workspace.

## Not included

- Durable workflows written as code: write them as [workflow Actions](ACTIONS.md#durable-workflows) instead.
- Concurrency limits per flow.
- Running a Flow as a step of a Procedure.
- Editing a flow together live, as Actions allow.

## Verification

- `internal/modules/flows` tests cover expressions (values, objects, template strings, errors and a runaway loop stopped after a second), definition checks and failure messages.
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
- `web/tests/flows.mjs` builds a flow in the browser, covering:
  - inserting steps, typing a script, Action and loop steps, and expression inputs
  - grouping and collapsing, duplicating, deleting and moving steps, and a Markdown note
  - saving, a test run and a run with step states and results
  - YAML import and subflow expansion
  - the workspace inspector, Schedules and the phone layout
