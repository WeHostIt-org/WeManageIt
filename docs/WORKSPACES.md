# Automation workspaces

Automation workspaces organize Actions (shown as **Scripts** in the sidebar), [Flows](FLOWS.md), [Apps](APPS.md), Procedures, Schedules, [HTTP routes](HTTP-ROUTES.md), [Triggers](TRIGGERS.md), [connection resources](AUTOMATION-RESOURCES.md) and [pipelines](AUTOMATION-PIPELINES.md). Each workspace has its own members, folders, trash and settings. They are separate from the product areas in the header (Overview, Infrastructure, Automation and so on): a workspace is a namespace inside **Automation**, chosen with **Automation workspace** at the top of the Automation sidebar. The **AI Usage** and **AI Evaluations** pages of a workspace are in the [Artificial Intelligence](AI.md) area and show the workspace last chosen in Automation.

The design follows [the Automation workspace design plan](AUTOMATION-DESIGN-PLAN.md). Versions, Git sync, forks and promotion from a development workspace to its production one are described in [Delivery](DELIVERY.md).

## The default workspace

Every installation has a **Default** workspace. Actions, Flows, [Apps](APPS.md), Procedures and Schedules that existed before workspaces are in it, and so is anything created without naming a workspace: the API without `workspaceId`, imports, and the Procedures and Schedules that backup policies and database backups create. The default workspace cannot be deleted.

## Who can do what

| | Administrators | Workspace admins | Developers | Operators | Viewers | Others |
|---|---|---|---|---|---|---|
| See the workspace, its items, definitions, runs, folders, members and trash | Every workspace | Yes | Yes | Yes | Yes | Not found |
| Search its content | Yes | Yes | Yes | Yes | Yes | No |
| Run Actions, Flows and Procedures | Yes | Yes | Yes | Yes | No | No |
| Create, edit, test and deploy Actions, Flows, apps and Procedures | Yes | Yes | Yes | No | No | No |
| Manage members, invitations, settings, folders and permissions | Yes | Yes | No | No | No | No |
| Change Schedules and HTTP routes of the Flows and Actions they can edit | Yes | Yes | Yes | No | No | No |
| Schedule Procedures, move items between workspaces, tag them, restore them from the trash | Yes | No | No | No | No | No |
| Create and delete workspaces | Yes | No | No | No | No | No |

Workspace roles reach the item operations themselves (`/api/actions/{id}`, `/api/flows/{id}/run` …): the server raises such a request to the role the operation needs, for that one item, and records why (see [Permissions](PERMISSIONS.md#what-a-permission-allows)). Runs queued this way carry that delegation; Jobs checks it again when they start, and the Action's API credentials act with the person's own access, not an administrator's. Steps of a Flow or Procedure inherit the delegation of the run that started them. Schedules and HTTP routes run as whoever saved them last, raised for their one item the same way ([Schedules](SCHEDULES.md#who-can-schedule)).

Flows follow these roles everywhere, their runs included (`/api/flow-runs/{job}/…` take the access of the run's Flow): Viewers read a Flow and its Executions, Operators also run, cancel and retry its runs, and Developers and workspace admins edit, test and co-edit it. Everyone in a workspace sees **Flows** in the sidebar, with the Builder read-only below write access. **Settings → Flows** (the binary data store and private hosts) stays with instance administrators. A Flow's runs act with their owner's rights: who started them, or for its Webhook, Form and WeManageIt Event triggers whoever last saved it. See [Flows: Permissions](FLOWS.md#permissions).

An Action's script is readable by every member who may read it, so keep secrets in Shared configuration rather than in scripts. Administrators are never members: they have every workspace. Workspaces a person cannot see answer 404, so their names do not leak.

## Folder and item permissions

Folders and items can be shared with members and workspace groups, as **read**, **run** or **write** (edit). Sharing raises what a member's role allows on the folder's items or the item; it never lowers it. Workspace admins share anything; a folder's owners share their folder and its items, and edit its items.

A **restricted** folder hides its items from members who are not workspace admins, its owners, or named in its permissions (directly or through a group): they do not see them in the catalog, details or search, and cannot run or edit them, whatever their role. Runs already queued from such an item stop being permitted.

Permissions are listed under **Folders → Share**, and in the API as `GET /api/workspaces/{id}/permissions`.

## Members and invitations

Under **Workspace Settings**, workspace admins invite an existing account by its exact user name, as a viewer, operator, developer or workspace admin. The account cannot be browsed from there. The invitation appears on the invitee's **Workspace Home**, with a count in the sidebar, until they accept or decline it or it expires after 14 days. Inviting again renews it. New people still join through registration and approval or an identity provider first.

Workspace admins change roles and remove members; anyone can leave. A member who leaves stops owning the workspace's folders.

## Workspace home

**Workspace Home** is the workspace's catalog, and the page the Automation area opens on (it lists first in the sidebar, before the Change Calendar):

- **Recent Failures**: items whose last run failed, the latest first. Choose its heading to close or open it; this browser remembers which.
- **Search Content** (see below).
- **All items**: every Action, Flow, App, Procedure, Schedule, connection resource and pipeline, with its tags and last run; its type, folder and description sit under its name, and its modification time under its last run. You can filter by type, folder (including *No folder*), tag and text in names and descriptions.

Selecting an item shows its details:

- its definition: an Action's script and default arguments, an Outline Flow's steps drawn as a graph, a Procedure's stages, or a Schedule's timing (open a Builder Flow in **Flows** to see its canvas)
- its last 20 runs, with their output and results; an Outline Flow run also shows each step's state on the graph, and members can open its steps' executions
- for workspace admins and people who may edit it, its folder
- for developers, **Open in** the item's page (for example **Open in Flows**)
- for administrators, also **Edit Tags**, **Move** and **Delete**

## Groups

Workspace admins and administrators name groups of the workspace's members in **Workspace Settings → Groups**. [Approvals](APPROVALS.md) can be limited to a group's members. Removing a member takes them out of its groups.

## Folders

Folders group a workspace's items. Each folder has owners: members who manage it (name, description, owners, restriction and sharing) and edit its items, together with the workspace admins. Workspace admins and people who may edit an item file it in folders from the item's details. A folder can only be deleted when it is empty.

## Tags

Items use the same tags as other resources: administrators edit them from an item's details (**Edit Tags**), and the catalog filters by them.

## Search

**Search Content** looks through:

- names and descriptions
- tags and folders
- Action scripts and default arguments (decrypted on Core)
- Procedure definitions
- Schedule timing and the Procedure each Schedule runs

Each item shows up to five matches, with line numbers in scripts. By default it searches the selected workspace; **All my workspaces** searches every workspace you can see. The API is `GET /api/workspaces/search`.

## Moving items

Administrators move an item to another workspace from its details. Its folder stays behind. A Procedure or Flow takes its Schedules with it. A Schedule always lives in the workspace of what it runs, and saving a Schedule with a Procedure or Flow from another workspace moves the Schedule there. A move fails if the name is already taken in the destination.

## Names

Names are unique within a workspace, so the same name can exist in two workspaces. The CLI accepts `workspace/name` when a name is ambiguous, for example `wmi actions run "Platform Operations/cleanup"`. IDs always work.

## Trash

Deleting an Action, Flow, Procedure or Schedule moves it to its workspace's **Trash**. This applies in each of their pages, the item details and the API. A Procedure or Flow that Schedules run cannot be deleted until the Schedules are.

Administrators restore items or delete them for good. Restoring:

- keeps the item's ID, so its run history and links still match
- brings back its tags and folder; the folder is dropped if it was deleted
- brings Schedules back disabled, so a missed run does not start on its own, and only after their Procedure is back
- fails if the name has been taken since

What a restore does not bring back:

- a Schedule's occurrence history, which is deleted with the Schedule
- a Procedure's webhook delivery history

Entries are removed for good after the workspace's retention, 30 days by default and 1–365 days under **Workspace Settings**. The trash keeps the stored item as it was, so Action scripts and webhook secrets stay encrypted.

## Co-editing Actions

When several administrators open the same saved Action, they edit it together:

- Each person's changes appear for the others as they type.
- Everyone's cursor is shown with their name, and the editor lists who else is editing.
- Saving creates a version as before, and Core tells everyone else, so their next save builds on it.
- If the Action is deleted, the others are told.

Core relays the edits (Yjs updates) over a WebSocket and keeps them in memory while anyone has the Action open. A newcomer receives the same document, and a long session is compacted into a snapshot. When the last person leaves, unsaved changes go with them. If the connection drops, the editor keeps your text as a local editor; reopen the Action to edit together again. Co-editing needs a single Core replica, like terminals.

## Settings

Each workspace has a name (1–80 characters, no slash), a description, a colour, and how long deleted items are kept. Its **Encryption key** seals its [connection resources](AUTOMATION-RESOURCES.md#workspace-key)' secrets; workspace admins rotate it there. Workspace admins change them; administrators create and delete workspaces. A workspace can only be deleted when it is empty, and its folders, members, invitations and trash go with it.

## Error handler

**Workspace Settings → Error Handler** names an Action of the workspace that runs whenever one of the workspace's Actions or Flows fails. It gets these arguments, and keeps those it declares:

| Argument | Value |
|---|---|
| `workspace`, `workspaceId` | The workspace's name and ID. |
| `kind`, `item`, `itemId` | `action` or `flow`, and the item's name and ID. |
| `job` | The failed run's execution ID. |
| `startedBy`, `startedAt`, `finishedAt` | Who started the run, and when it started and ended. |
| `error` | The end of the run's output (up to 4,000 characters), where the error is. |

A handler can post to a chat, open a ticket or retry, for example.

- Each failed run starts the handler **once**, even when several Cores share the database. Failures are found within about five seconds. A run that failed before the handler was set, or more than an hour before Core noticed it, is not handled.
- **Flow steps and Procedure stages** are handled through the run that started them, not one by one. The **handler's own failures never start it again**.
- **Test runs** from the Action and Flow editors are left out, unless **Also handle failed test runs** is on. Then only test runs that fail after it was turned on are handled.
- **Leave Out** items whose failures should not start the handler.
- Schedules keep their own error and recovery handlers (see [Schedules](SCHEDULES.md)). A failed scheduled run starts both.

The handler runs **as the administrator who set it**, like a Schedule. Only administrators set or turn off the handler. Workspace admins see it and what it handled. When that administrator can no longer run Actions (their role changed or their account was disabled), failures are still listed, with the reason the handler did not start. Set the handler again to fix it.

**Recently handled** lists the last 20 failures with the handler run each started and its state. Handled failures are kept 30 days. Setting, changing and removing the handler are recorded in Activity (`workspace.error_handler.set`, `workspace.error_handler.clear`).

## Across the instance

**Settings → General → Workspaces Across the Instance** lists every workspace with its colour, trash retention, items, members and workspace admins. Administrators can read it. **Super administrators** (see [Permissions](PERMISSIONS.md)) can also change it:

- **Change many workspaces at once.** Select workspaces, then set the trash retention or colour. You can also add a person (or change their role) in every selected workspace, or remove them. A person removed this way also leaves the workspace's groups and stops owning its folders, as when they leave. Administrators have every workspace already and cannot be added. The change happens in one transaction, with one Activity record per workspace (`instance.workspaces.change`).
- **New workspaces start with**: a colour, a trash retention and members with their roles. They apply when a workspace is created without its own colour or retention. Default members who are no longer active, or have since become administrators, are skipped. Recorded as `instance.workspace_defaults`.

Each workspace still has its own **Workspace Settings** for everything else. The API is `GET`/`PUT /api/instance/workspaces` and `PUT /api/instance/workspace-defaults`.

## API

See [API.md](API.md#automation-workspaces).

## Not covered yet

- Durable workflow tasks started by runs that a workspace role raised (they need an administrator actor).
- Favourites for a single Flow, Script or App: their pages open an item once from a link and then drop it, so it cannot be pinned. Workspace pages can be starred, and appear in the sidebar's Favourites block; see [Quick Access](QUICK-ACCESS.md). Recently opened items are under Recent in the Quick Access menu.

## Verification

- `internal/server` `TestInstanceWorkspaces` covers settings across workspaces: changing many workspaces at once (retention, colour, members added, re-roled and removed, with their groups), validation, defaults for new workspaces and explicit values winning, read-only access for other administrators, 403 for viewers, and audit records.
- `internal/server` `TestAutomationWorkspaces` covers:
  - the default workspace and per-workspace names
  - invitations: expiry, declining, accepting, and administrators already having access
  - every role's permissions, and 404 for outsiders
  - folders with owners
  - the catalog with filters, tags, details and runs
  - search across visible workspaces only
  - moving items
  - the trash: name clashes, Schedules restored disabled after their Procedure, purging and retention
  - deleting workspaces
  - the co-editing relay: seeding, late joiners, presence, save and delete notices, and compaction
- `internal/server` `TestWorkspaceErrorHandler` runs a handler with real Deno, once per failed Action and Flow run. It also checks that these do not start it:
  - failures from before the handler was set
  - items left out, Actions of other workspaces, and test runs (until they are included)
  - a second sweep of the same failure
  - a demoted owner (the reason is recorded instead)

  It also checks the handler's arguments and access: administrators set it, outsiders get 404.
- `web/tests/automation-workspaces.mjs` drives the real server in the browser:
  - creating a workspace, Actions scoped to it, folders, filters and search
  - an invitation accepted by a read-only viewer
  - two administrators co-editing an Action, with presence, remote cursors and save notices
  - the trash, and the phone layout

## Desktop app

The desktop app chooses the Automation workspace in the sidebar, as the web does, and shows Workspace Home, Folders, Trash and Workspace Settings natively: invitations, search, item details with their runs, moving, tagging and deleting items (to the trash), folders with their owners and sharing, restoring from the trash, the workspace's details, members' roles, invitations, groups, the error handler, rotating the encryption key and creating workspaces. Removing members, leaving, revoking invitations or shares, deleting folders, groups or workspaces and deleting from the trash for good open the browser.
