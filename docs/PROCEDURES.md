# Procedures / workflow automation

Procedures combine existing operations into named, versioned workflows. Administrators can create, edit, reorder stages, delete definitions, and run them from **Automation → Procedures**, the API, or a signed webhook. Runs and their child operations remain available in **Executions**, including after leaving the page or deleting a definition.

Procedures belong to an [automation workspace](WORKSPACES.md): **Procedures** lists and creates them in the selected workspace, and names are unique per workspace. Deleting moves a Procedure to the workspace's trash; one that Schedules run cannot be deleted until they are. Moving a Procedure to another workspace takes its Schedules along.

## Actions and targets

Supported actions are:

- Git: `git.sync`, `git.deploy`. They keep the Git module's HTTPS, credentials, branch/pin, stale-version and Compose restrictions.
- Compose stacks: `compose.validate`, `compose.deploy`, `compose.start`, `compose.stop`, `compose.down`.
- Environments: `image.pull` (public images), `image.updates` (an [image update](IMAGE-UPDATES.md) check) and `vulnerability.scan`.
- [Checkouts](CHECKOUTS.md): `checkout.pull`, `checkout.run`; [image builds](BUILDS.md): `build.run`.
- Backups: `database.backup`, `backup.run` and `backup.restoretest` (backup policies), `backup.verify` and `backup.replicate` (backup repositories). Backup policies and database backups create their own Procedures; see [Backup policies](BACKUP-POLICIES.md).
- `action.run` (below), and steps installed plugins add (`plugin:<plugin>:<step>`, such as the Pangolin plugin's changes and recoveries).

A standalone app ([Editions](EDITIONS.md)) offers only the steps of the parts it runs: WeRecoverIt has the backup steps and `database.backup`; WeMonitorIt and WeObserveIt have only `database.backup`. Core refuses to save or run a Procedure with another step there, and `GET /api/procedures/targets` lists only the targets of its own steps. A Procedure from the full WeManageIt keeps such steps, marked Not Included in the editor, until they are removed.

Compose, image and other actions use the existing execution handlers, including agent routing. Recurring runs are available through the separate [Schedules module](SCHEDULES.md).

Each action selects either explicit resource IDs or a set of environment tags. All tags must match. Stack tags come from their environment; repository tags come from the configured deployment environment. Sync-only repositories without an environment can be selected explicitly. Image pulls target environments and require an image reference. Missing explicit resources or a tag filter matching nothing reject the run instead of silently skipping work.

**Run an Action** (`action.run`) targets Actions by ID or by their tags. It runs each Action's deployed version, never a draft, as the Procedure's actor. **Action inputs** (`arguments`, a JSON object of up to 16 KiB) are merged over each Action's defaults and checked against its inputs when the Procedure run is requested, and the deployed version is captured then. Invalid inputs reject the run before anything is queued. Only Action steps take inputs. See [ACTIONS.md](ACTIONS.md#calling-actions).

An Action placed on [Server hosts](ACTIONS.md#scripts-on-server-hosts) runs as one host run on all its Servers: the step's actor must be an instance administrator acting as themselves (not raised by a permission) with manage access to every target. The run always waits for its own [Approval](APPROVALS.md#scripts-on-server-hosts), even when **Run Without Approval** is on, and the step waits for the Approval and every Server within its execution timeout (30 minutes by default). Cancelling the step cancels the host run. The step fails when any Server failed or stayed offline; skipped Servers do not fail it.

Examples: pull images across production environments, then deploy saved stacks; synchronize repositories in one stage, then deploy Git-backed projects in the next. A `git.deploy` fetches again at execution time according to existing Git semantics; an earlier sync does not pin its commit.

## Execution guarantees

- Runs snapshot the procedure, expanded targets and module-prepared operation payloads at submission. Credentials and Compose contents remain encrypted in the Jobs payload. Editing a procedure before its queued run starts causes that run to fail. Editing/deleting an already-running procedure does not change its accepted snapshot.
- Stages execute sequentially. All operations in a stage enter the queue in one transaction or none do. They may run in parallel, subject to the global worker limit (1–4). A single-worker configuration still progresses normally. Up to four procedure coordinators can run separately from the operation-worker limit; coordinators only queue and observe jobs.
- Each child is an ordinary persisted job with the original module's resource lock, authorization check, encrypted payload/output, audit records and timeout. Git and Compose actions targeting the same endpoint/project conflict. Conflicts reject the stage, without retry or partial stage insertion. Put operations sharing a resource in different stages.
- A stage waits for all its children to finish. Any failed, interrupted or independently cancelled child prevents later stages from starting; successful siblings are not rolled back. Child output is accessible from **Stage executions** in the parent's progress dialog.
- Cancel the parent through the UI or `POST /api/jobs/{id}/cancel`. Pending children are cancelled transactionally, running children are asked to stop, and no later stage is accepted. Child resource locks remain until those handlers finish, even if the parent has already finalized. Changes already applied are not rolled back, and remote engine operations may still finish.
- Each stage rechecks that the original actor is an active administrator; child workers recheck before starting. Webhook runs use the last-saving administrator. Disabling or demoting that account prevents new stages/operations.
- Restart recovery fails interrupted coordinators and running children and cancels their pending children. It never automatically replays those operations. A procedure still pending at restart remains queued and undergoes normal version/authorization checks.
- Queue pause prevents dispatch of new coordinators and children. Already-running work finishes. A coordinator may queue its next stage while paused; those children wait. The configured execution deadline applies to both the overall procedure (including queue waits between stages) and each child individually.

Limits: 16 stages, 16 action selectors per stage, 64 selectors total, at most 64 expanded operations, and an 8 MiB encrypted-job input limit measured before encryption. Nested procedures, automatic retries, rollback and conditional branches are not supported; [Flows](FLOWS.md) have branches, loops, retries and failure handlers. Scripts run only as Action steps.

## API

All `/api` routes require an administrator session/API key and the normal `X-WMI-Request: 1` mutation header.

| Route | Purpose |
|---|---|
| `GET /api/procedures` | Definitions and version numbers; never webhook secrets |
| `GET /api/procedures/targets` | Available repositories, stacks and environments with inherited tags |
| `POST /api/procedures` | Create a definition |
| `PUT /api/procedures/{id}` | Edit using the current `version` |
| `DELETE /api/procedures/{id}` | Move to the workspace's trash using body `{"version":1}`; retains execution history |
| `POST /api/procedures/{id}/run` | Submit body `{"version":1}`; returns 202 Job + Location |
| `POST /api/procedures/{id}/webhook-secret` | Generate/rotate a secret, returned once |
| `GET /api/procedures/runs/{job-id}/children` | Child jobs, including `parentId` and zero-based `stageIndex` |
| `GET /api/jobs/{job-id}` | Parent or child state and output |
| `POST /api/jobs/{job-id}/cancel` | Cancel a parent or an individual child |

Example definition (replace IDs with actual resources when using explicit targets):

```json
{
  "name": "Production rollout",
  "description": "Warm the image cache, then deploy",
  "webhook": false,
  "stages": [
    {
      "name": "Pull images",
      "steps": [{"action":"image.pull","targets":[],"tags":["production"],"image":"nginx:stable"}]
    },
    {
      "name": "Deploy stacks",
      "steps": [{"action":"compose.deploy","targets":[],"tags":["production"]}]
    }
  ]
}
```

Saving performs structural validation; target resolution and snapshots happen when submitting a run. Runs with missing targets, incompatible configuration or duplicate resources in a stage are rejected. Stale versions, busy procedure resources and reused delivery IDs with different bodies return conflicts. No request body can override the saved workflow through the webhook.

## Signed webhooks

Enable the procedure's webhook and generate its secret in the UI. Configure an external automation/CI caller to POST to `/hooks/procedures/{id}` with:

- `X-WMI-Timestamp`: current Unix seconds, within five minutes of server time.
- `X-WMI-Delivery`: a unique UUID for the logical delivery; reuse it on retry.
- `X-WMI-Signature`: `sha256=` followed by the hexadecimal HMAC-SHA256 of `timestamp.delivery.body`, using the secret as the key. The timestamp, delivery and exact raw body are concatenated with literal periods.

Payloads are bounded to 64 KiB and are not interpreted as actions. Accepted delivery IDs and body hashes are stored atomically with job insertion. Retries with the same delivery ID/body return 200 with the original `jobId`, including after completion; conflicting bodies return 409. A fresh timestamp/signature can be used on retry. Failed or busy submissions are not recorded as accepted. Secret rotation invalidates the old key immediately; disabling the webhook or revoking its administrator blocks subsequent calls. Delivery records currently have no automatic retention/pruning.

This is the WeManageIt signed-webhook format. Native Git provider push payload/signature adapters for Procedures are separate from the Git repository module's existing push webhooks.

## Verification and deployment acceptance

`internal/modules/procedures/procedures_test.go` covers PostgreSQL persistence, parallel and sequential stages, single-worker progress, failure barriers, parent/child cancellation, atomic resource conflicts, tag snapshots, encryption, stale edits, revoked owners, restart recovery, Git/Compose adapters, signatures, rotation and concurrent delivery deduplication. Existing Jobs, Git, Compose, agent, authentication and server suites exercise regressions.

`web/tests/procedures.mjs` exercises the real API through the browser: creation, stage ordering, tag selection, editing, queued execution/cancellation, signed webhook deduplication, reload persistence, deletion and desktop/mobile layout. Its queue is deliberately paused, so it does not operate a live Docker engine. Run against a fresh disposable workspace using `WMI_BASE_URL`, `WMI_SETUP_TOKEN`, optional `WMI_BROWSER_EXECUTABLE` and `WMI_SCREENSHOT_DIR`. Optional `WMI_SERVER_EXECUTABLE` starts a server with the supplied `DATABASE_URL`, `DATA_DIR` and `LISTEN_ADDR` and reads its test setup token.

Before production acceptance, run a two-host workflow with real Docker/Compose/Git workloads, exercise cancellation and failure between stages, verify persistent volumes and resource locks, test signed deliveries from the deployed CI caller, and restart during an active stage. Confirm no unwanted operations replay. Track this as `PR-LIVE` in the feature checklist.

## Desktop app

The desktop app shows Procedures as the web does, with the stage editor: Create Procedure, Edit, Run Procedure, Delete (to the trash) and generating or rotating the webhook secret, which is shown once, are native.
