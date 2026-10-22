# 15. Workspace and workflow authorization

Fixes the workspace and workflow findings in the 2026-10-20 audit's addendum
(C3, H11, H12, H13 and the Mediums and Lows after them).

They share a root cause. A workspace role raises a request to administrator
for that one operation (auth's `serveAs`), so the handler sees `RequireRole(admin)`
pass, `workspaces.Role` answer `owner` and `ItemLevel` answer 3. Everything else
the body names has to be checked against the caller's own access. Handlers now
do that with `workspaces.Caller` (the request's user with the role it was raised
from), `CallerRole`, `CallerItemLevel` and `RequireDeveloper`.

## Flow editor: check, test and import (C3)

- `POST /api/flows/test` and `POST /api/flows/check` need the caller's own
  developer (or admin) role in the workspace the body names (the default
  workspace when it names none). With `flowId`, they also need it in the flow's
  workspace and write on the flow (`ItemLevel` 3). A `workspaceId` that differs
  from the flow's is refused.
- The editing helpers (`/api/flows/check`, `/test`, `/openflow`,
  `/api/actions/infer`, …) no longer grant `workspace:*:developer`. They grant
  `workspace:<id>:developer` for the body's `workspaceId`, the workspace of its
  `flowId`, or, for helpers that name none, the default workspace or the first
  one the caller develops in. Test runs are re-checked against that one
  workspace when they start.
- Resolving a flow's steps for a raised caller needs membership of the
  workspace, and run access (`ItemLevel` 2) to every Action a `script` step names.

## Shared values and Docker servers (H11)

Shared configuration values are instance-wide. Each workspace now has a list of
the shared values its members may bind:

- `GET /api/workspaces/{id}/shared-values`: for members.
- `PUT /api/workspaces/{id}/shared-values` `{names, version}`: for
  administrators acting as themselves, not through a raised request.

Saving an Action, saving a draft, testing it, and an inline Flow step, when done
through a workspace role, may name only listed values (the SSH secret, the SQL
connection and environment bindings). Naming a Docker server (`settings.environmentId`,
also as the container sandbox's server) needs `server:<id>:execute`. App tables
added or changed through a workspace role may only use listed connections, and an
app's Docker server needs execute too. Administrators acting as themselves bind
anything, as before.

Secret-picker run inputs (`x-wmi-resource: secret`) of a run queued through a
workspace role or a permission resolve only to a value the input lists (`enum`),
its default, or one the workspace may use. Runs queued by an administrator acting
as themselves pick any value.

## Apps publish access and tables with a deploy (H12)

- Each build keeps the app's access, settings (guest providers and groups, the
  Docker server, the timeout) and tables when it is queued. `/apps/<path>`, its
  backends and its tables follow the deployed build's, so saving an app changes
  nothing its users see until someone deploys it. Existing builds take their
  app's current values when upgrading.
- An app that was never deployed serves nothing and has no tables. It keeps its
  saved access, so guests are still offered the sign-in.
- Through a workspace role, an app's access and guest providers and groups cannot
  change. That stays with administrators acting as themselves.
- With *Restrict public apps*, the delivery guard refuses apps open to guests as
  well as apps open to anyone.

## What runs as an administrator was written by one (H13)

Schedules, HTTP routes, triggers and workers start Actions and Flows as an
administrator (the Schedule's owner, the route's owner), but workspace developers
edit them. A run as an administrator now starts only when everyone who last saved
the code it runs is that administrator or another active administrator. That covers
the Action, the shared modules it imports, a Flow, its subflows and its steps'
Actions. Otherwise the start fails with `actions.UnreviewedError`. Schedules record
the occurrence as *blocked* with the reason (the check Action, the target, and the
error and recovery handlers alike), instead of retrying. To confirm the change, an
administrator reviews it and saves or deploys it again.

## Promotions

- Refreshing a promotion makes whoever refreshed it the requester, so they cannot
  review it.
- Nobody who changed a promoted item in the source since it last matched the
  target can review it (from the source's version history; every version of a
  new item counts).
- Reviews are kept and de-duplicated by account ID.
- `runAs` is the requester or the identity the target workspace's delivery
  settings name (whoever saved them). This is checked on request, on refresh
  (otherwise it is dropped) and on apply.

## Approvals

- Answering a remediation plan's approval needs the *Remediation approval*
  right when duties are separated (super administrators excepted), as reviewing
  the plan does (`auth.Module.Separated`).
- An approval keeps who belonged to its groups when it opened. People who join
  a group later cannot answer it. Approvals opened before this change still check
  the groups live.
- `GET /api/approvals/{id}` returns the token links only for approvals a link
  may answer, not for approvals that need a signed-in person or a group.

## Smaller fixes

- `GET /api/workspaces/{id}/runs/{job}` needs read access to the item that ran,
  so a restricted folder's runs are hidden like its items.
- Restarting a test run of a flow is refused. A restart whose plan differs from
  the run's (for example `latest`) asks its approval steps again.
- Restoring and purging trash entries go through the delivery guard, like other
  changes to a protected workspace.
- Workspace invitations refuse guest accounts.

## API changes

- New: `GET /api/workspaces/{id}/shared-values`, `PUT /api/workspaces/{id}/shared-values`
  (schemas `WorkspaceSharedValues`, `WorkspaceSharedValuesInput`).
- `Review` (promotions) gains `reviewerId`.
- `POST /api/flows/test` and `/check`: 403 for a caller without the developer
  role there or write on the flow, and for a `workspaceId` that differs from the
  `flowId`'s workspace.
- `POST /api/promotions`: 403 for a `runAs` that is neither the requester nor the
  target's configured identity. `POST /api/promotions/{id}/review`: 403 for
  authors of the changes. Refresh sets `createdBy`.
- `POST /api/workspaces/{id}/trash/{entry}/restore` and `DELETE …/trash/{entry}`:
  403 in protected workspaces for people who do not bypass them.
- `POST /api/workspaces/{id}/invitations`: 409 for guest accounts.
- `GET /api/approvals/{id}`: no `urls` for approvals a link cannot answer.
- Schedule occurrences can be `blocked` with an *UnreviewedError* reason.

## Not covered

- Webhook `flow.run` and `procedure.run` triggers prepare through
  `PrepareSchedule`, which has no actor, so they are not checked for unreviewed
  code yet.
