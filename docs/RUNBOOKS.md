# Runbooks

A Runbook writes down how your team handles a situation, step by step: what to look at, what to check, what to record, and which Action, Procedure or Flow fixes it. People work through a **run** of it, and every run is kept with who did each step, what they answered and what the steps it ran printed.

Runbooks live in **Automation → Runbooks** and belong to an [automation workspace](WORKSPACES.md). Unlike Procedures, which run unattended from start to end, a Runbook waits for people: it is the checklist an on-call engineer follows, and it can run existing automation as one of its steps. It never duplicates a Procedure; a step runs one.

## Steps

Steps run in order. Each has a title, optional Markdown text (read with the Wiki's reader, so it can only ever be text and links), an optional section heading such as Diagnose or Fix, and a kind:

- **Instruction**: text to read and follow, marked done by hand.
- **Check**: a question with two to eight answers, each passing or failing. A failing answer fails the step and shows its *If this fails* text. A Check can require a note.
- **Input**: values to record (text, number, choice, or the name of a shared value). Later steps use them as `{{inputs.name}}`. A secret field takes the **name** of a shared value, never the secret itself.
- **Run Action**, **Run Procedure** and **Run Flow**: run an existing item **as the person who runs the step, with their own access**. Action and Flow steps take JSON arguments with placeholders: `{{subject.id}}`, `{{subject.kind}}`, `{{subject.name}}`, `{{subject.serverId}}`, `{{incident.id}}`, `{{incident.number}}`, `{{incident.title}}`, `{{run.id}}`, `{{run.number}}` and earlier inputs. An optional **Pass when** is a [Flow expression](FLOWS.md) over `result`, such as `result.healthy === true`. The step's output is captured, masked as all job output is, and shown live beside the step.
- **Approval**: waits in [Approvals](APPROVALS.md) for someone else. It can be limited to workspace groups and to Administrators or Operators, and waits up to the hours set (24 by default). Whoever asks for the approval never approves it.

A step may be **optional** (skipped without a reason). Run steps **make a change** unless marked otherwise, and other steps can be marked as making one; [freeze windows](CHANGE-CALENDAR.md#runbooks) hold them: blocking freezes refuse new runs, steps done by hand that make a change ask the gate when marked done, and Run steps are held when their execution starts. A Runbook has at most 100 steps.

## Versions

Editing changes a **draft**: **Save Draft** keeps it, **Discard Draft** drops it, and **Publish** makes it the next version with a change note, showing which steps were added, changed or removed. Runs follow the published version they started on; editing never changes a run in progress. **Versions** lists every version, with what changed from the one before.

Deleting a Runbook stops it being offered and run. Its versions and runs are kept, and **Show deleted Runbooks** restores it. Nothing is deleted permanently.

## Where Runbooks are offered

**Applies To** links a Runbook to Servers, Stacks, inventory assets, Server tags, alert types and Alerters. Linked Runbooks appear in a **Runbooks** panel:

- on an [incident](INCIDENTS.md), ranked by how well they match: its alert types first, then its Servers, Stacks and assets, then the tags of its Servers;
- on a Server's and a Stack's overview;
- in notifications: alerts sent through a linked Alerter, and incident notifications, carry a link to the best match.

The panel also lists the runs started there. Nothing starts a run on its own.

### In other workspaces

Infrastructure, Incidents and Backup & Recovery can have a **Runbooks** tab of their own under [Related Activity](WORKSPACE-SWITCHER.md#related-activity). It lists the Runbooks linked to the workspace, and their runs; **All Workspaces** lists every one. **Applies To** decides: a link to a **Workspace** itself, to a Server, Stack or asset, or to an alert type counts for its workspace, and links to alert types and Alerters count for Incidents too. A Runbook written in a workspace's tab is linked to it at once.

## Runs

**Start Run** starts a run of the published version, optionally for a Server or Stack (the *subject*) and an incident. A run started from an incident adds *Runbook started*, each step, and *Runbook completed*, *failed* or *abandoned* to the incident's timeline. A start can name the published version the person confirmed (`version` in the API, `--version` in the CLI, and always from a Docs page's live block): if the Runbook was published again meanwhile, the start is refused (409) and the person looks again.

Runs are numbered across the instance and shown as `RUN-<n>`; numbers are never reused. On the run's page (`#runbook-run/<number>`) each step shows what to do and its controls: **Mark Done**, a Check's answers, **Record** for inputs, **Run** (confirming the item and its arguments first), **Request Approval**, **Skip** (with a reason unless the step is optional), **Retry** a failed step, and **Cancel** a running one. Earlier attempts are kept. The page updates live for everyone on it; when two people act on the same step at once, the second is told to reload.

**Finish Run** closes a run whose steps are all done or skipped; **Finish as Failed** closes it as failed; **Abandon Run** cancels running steps, withdraws waiting approvals and keeps everything done. **Copy Summary** copies the run as Markdown for a ticket or an incident review.

## Who may do what

Runbooks follow workspace item levels: members who can **read** a Runbook see it and its runs; who can **run** it starts runs and runs its Run and Approval steps (Run steps also need access to the item they run); who can **write** it edits and publishes it. On an incident, its commander and responders may do the manual steps (Instruction, Check and Input) of runs started from it, even with read access only. Every start, step, finish and change is audited; inputs are audited by field name only.

## Inside a Tenant

A [tenant](TENANTS.md) has Runbooks of its own under **Runbooks** in its sidebar; the platform's are never shown there, and the platform never shows a tenant's. Owners, Admins, Operators and people with a custom role that has **Runbooks: Write and Run** make, publish and run them; everyone else in the tenant reads them.

A tenant's steps are **Instruction**, **Check** and **Input**. Run steps, approvals, Shared Value inputs, Applies To and starting a run from an incident, Server or Stack use the platform's own Actions, Procedures, Flows and secrets, so they are not offered. Steps can be assigned to the tenant's members. Run numbers are shared by the whole instance, so a tenant's own numbers have gaps.

## API

The routes are under `/api/runbooks` and `/api/runbook-runs`, listed in the [API reference](API.md):

- `GET/POST /runbooks`, `GET/PUT/DELETE /runbooks/{id}`, `POST /runbooks/{id}/restore`, `DELETE /runbooks/{id}/draft`, `POST /runbooks/{id}/publish`, `GET /runbooks/{id}/versions[/{version}]`, `PUT /runbooks/{id}/links`;
- `GET /runbooks/suggest?incident=|stack=|environment=`;
- `POST /runbooks/{id}/runs`, `GET /runbook-runs`, `GET /runbook-runs/{id}`, `POST /runbook-runs/{id}/steps/{step}/{done|answer|input|run|approval|retry|cancel|skip|assign}`, `GET /runbook-runs/{id}/steps/{step}/output`, `POST /runbook-runs/{id}/finish|abandon`.

Step actions carry the run's `rev`; a stale one is refused with 409.

## Verification

`TestTenantRunbooks` (`internal/server`) covers Runbooks inside a tenant and that no tenant or the platform reads another's; `web/tests/tenant-runbooks.mjs` covers the pages.

- `go test ./internal/modules/runbooks` checks validation, placeholders, inputs, ranking and progress.
- `go test ./internal/server -run TestRunbooks` (with `TEST_DATABASE_URL`) runs a Runbook end to end: drafts, publishing, links, suggestions on an incident, a run through every step kind with a faked item run, permissions, stale revisions and the incident timeline.
- `npm run test:unit -- runbooks` checks the editor and run page helpers.

## Desktop app

The desktop app lists runbooks and runs as the web does, and New Runbook is native; the step editor and working through a run open in the embedded web view.
