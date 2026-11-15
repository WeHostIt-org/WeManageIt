# 16. Authorization delegation

Fixes the delegation findings of the 2026-11-14 security review: H-1 to H-5,
M-1, M-2 and M-5, and the Lows L-5, L-7 and L-18.

They share a root cause with workstream 15. Something acts with more
authority than the person who chose what it does: a request raised to
administrator for one operation (`serveAs`), an execution that runs as its
starter, or a start with no request at all (an Error Flow, a Schedule, a Git
webhook). Each fix checks the person who chose what runs, as well as the
person it runs as.

## Procedure targets (H-1)

A workspace developer is raised to administrator to save a Procedure in
their workspace, and its steps can name any server, stack, build, checkout,
backup policy or repository, or Action. Running it was authorized on the
Procedure alone.

- Every step on every target stands for the API request that does the same
  thing directly (`internal/server/proceduresteps.go`): `compose.down` on a
  stack is `POST /api/stacks/{id}/down`, `action.run` is
  `POST /api/actions/{id}/run`, and so on. A restore test counts as running
  its backup policy. `vulnerability.scan` sends the server in the body.
- A step is allowed for a person only when they could make that request
  themselves: auth's new `UserCan` runs the real authorization steps
  (separation of duties, rights, resource permissions, workspace roles, the
  operation's role) for an account that is not making the request, with its
  own role. Delegations never count, and an active elevation does.
- Plugin steps have no single direct request, so only active administrators
  may use them.
- Who is checked:
  - on save, the person saving, for every target. Tag filters are
    expanded to what carries the tags now.
  - on `POST /api/procedures/{id}/run`, the person running it and the last
    author (`owner_id`, whoever last saved it).
  - when the run starts (`procedure.run` executes), the run's actor (a
    person, a Schedule's owner or a webhook's owner) and the last author
    again, against the operations the plan recorded (`operations`). A
    target someone lost access to in the meantime stops the run.
- Runs queued before this change carry no `operations` and are not
  rechecked when they start.

## Granting only what you hold (H-2)

Identity administration "never grants rights its holder does not have".
That was enforced only for the holder's own principals.

- A delegated identity administrator (one who is not an administrator) may
  grant a permission, create a role template, or assign one, only when they
  hold every right and permission in it themselves. A permission is held when
  one of theirs has the same kind, the same target or `*`, at least its level,
  and all of its specific permissions. Super administrators are not limited,
  and administrators acting as themselves keep the existing rules.
- A service account the caller owns counts as the caller in
  `checkPrincipal`, as does a group with one in it. Changing its access is
  "changing your own access" and is refused through a delegated right.
- Through a delegated right, a service account can be created or changed
  only with a role up to the caller's own. A key can be made or rotated only
  for an account whose rights and permissions the caller holds.

## Run tokens (H-3)

The `wmia_` token given to a run authenticated as the person running it. So
a developer's code got an administrator's token as soon as an administrator
ran it, tested it, ran a Flow that calls it, or opened a signed-in route
backed by it.

**Design.** A run token now carries the lesser access of the person running
the code and the people who last saved it. This was chosen over refusing
interactive runs of other people's unreviewed code (the H13 rule), which
would stop administrators from running developers' Actions at all.

- When a run's token is issued, the code's editors are recorded on it as
  *caps*: who last saved the Action and the shared modules it imports, or the
  Flow for an inline script. The runner is left out. An editor whose account
  no longer exists becomes a cap that nobody satisfies.
- Every request made with the token must pass `UserCan` for each cap (same
  method, path and body) before it is authorized as the runner. So the code
  can do only what both its runner and its authors could.
- Code that only its runner wrote (the common case) is not affected.

What this does not do: the cap is checked at the authorization layer. A
handler that checks object scope as the runner (workspace membership, a
resource's *use* level) still checks the runner only. The cross-workspace
cases are covered by M-1 and M-2 below. Scoping tokens to an explicit list
of capabilities declared by the Action is a follow-up.

## Unreviewed starts (H-4, H-5)

Workstream 15 (H13) made Schedules, routes and triggers that start code as
an administrator check that an administrator last saved it. Four other
starts skipped the check:

- **Error Flow**: started as the failed run's owner, with its current
  definition.
- **Run Flow node with *Wait* off**: loaded and planned the target when the
  node ran, not when the run was planned. It now also needs the owner's own
  run access to the target.
- **Git webhook `flow.run`**: now `flows.PrepareWebhook`.
- **Git webhook `procedure.run`**: now `procedures.PrepareWebhook`. Procedure
  Schedules use the new `procedures.PrepareScheduled`, which checks the same
  way.

All of them now go through a reviewed start:

- The owner may run every sub-Flow.
- Everyone who last saved what runs is the owner or an active administrator
  (`actions.CheckReviewed`). For a Procedure that means the Procedure and the
  Actions of its `action.run` steps, with their shared modules.
- For a Procedure, the owner and the last author may run every step
  themselves (H-1).

A refused start is recorded as blocked. For a Flow that is `flow.run.blocked`
in the audit trail, for a Procedure `procedure.run.blocked`, for a webhook a
blocked delivery with the reason, and for a Schedule a blocked occurrence. It
also raises a new alert, **Unreviewed run blocked** (`run_blocked`, warning,
key `run_blocked:<item>`), so the owner hears about it. To confirm the
change, an administrator reviews it and saves it again.

## Run tokens across workspaces (M-1, M-2)

- **Data tables:** a run token lowers `POST /api/workspaces/{id}/datatables/query`
  from developer to operator only when the run belongs to that workspace
  (`connresources.JobWorkspace`). Any other run's token is treated as its
  person.
- **Connection resources:** `GET /api/connection-resources/value` refuses
  (403) a `workspaceId` other than the run's own workspace. Before, the
  `workspaceId` replaced the run's workspace.

## AI Agent tool approvals (M-5)

A tool call runs with the run owner's rights, and any member of the
workspace, Viewers included, could approve it.

- Tool approvals are opened with *Disallow self*, so whoever started the run
  cannot approve its tools.
- The `flow` approval kind now has a `Permit` check (`flows.PermitApproval`)
  for tool approvals: the approver needs run access to the Flow (so not a
  Viewer). When the run's owner is an administrator, the approver must be an
  administrator too.
- Approval nodes are unchanged.

## Smaller fixes

- **L-5:** `POST /api/flows/node-options` resolves options as the caller
  with their own role, not as the administrator the request was raised to.
  So developers no longer list every backup repository.
- **L-7:** restarting a Flow run reuses its inputs and earlier results, so
  execute on the Flow restarts only your own runs. Other people's need write
  on the Flow, unless you are an administrator acting as yourself.
- **L-18:** approvals of a Flow, or of a workflow's Action, are hidden from
  members who cannot read that item (for example in a restricted folder), in
  the list and by ID.

## API changes

- `GET /api/connection-resources/value`: 403 for a `workspaceId` other than
  the run's.
- `POST /api/procedures`, `PUT /api/procedures/{id}` and
  `POST /api/procedures/{id}/run`: 403 when the saver, the runner or the last
  author may not run a step on its target themselves.
- `POST /api/iam/permissions`, `POST /api/iam/roles`, `PUT /api/iam/roles/{id}`
  and `POST /api/iam/roles/{id}/assignments`: 403 for delegated identity
  administrators handing out what they do not hold, or granting to their own
  service accounts.
- `POST /api/iam/service-accounts`, `PUT /api/iam/service-accounts/{id}`, and
  the key creation and rotation routes: 403 through a delegated right for
  roles above the caller's, or accounts with access the caller lacks.
- Requests made with a run token: 403 when one of the code's other authors
  could not make them.
- `POST /api/flow-runs/{job}/restart`: 403 for another person's run without
  write on the Flow.
- `POST /api/approvals/{id}/approve` and `/reject`: 403 for AI Agent tool
  approvals answered by the run's starter, a Viewer, or a non-administrator
  when the run acts as an administrator.
- `GET /api/approvals` and `GET /api/approvals/{id}`: approvals of items the
  caller cannot read are left out, or 404.
- New alert type `run_blocked`.

## Tests

- `internal/server/security16_test.go`:
  - `TestProcedureTargets` (H-1).
  - `TestRunTokens` (H-3, M-1, M-2).
  - `TestUnreviewedStarts` (H-4 for the Error Flow and Run Flow, H-5 for the
    Flow webhook path).
  - `TestToolApprovalsAndRestarts` (M-5, L-7).
- `internal/modules/auth/holds_test.go`:
  `TestIdentityAdministratorGrantsOnlyWhatTheyHold` (H-2). In
  `TestRightsTemplatesAndSeparationOfDuties`, an identity administrator now
  grants only permissions they hold.

## Not covered

- **L-17** (live events tell people about writes to objects they cannot
  see) needs modules to register per-path read checks. **I-1** (in-process
  calls through the raw private mux skip `authorize`) has no caller that is
  not an administrator today. Both are left for a later workstream.
- **M-5:** the "This WeManageIt" MCP tools (`save_item`, `delete_item`) are
  still offered by default. Making write tools opt-in changes the Builder
  and is left to a follow-up.
- **H-3:** declared capability lists for run tokens, and caps on handler
  object checks (see above).
- **H-5:** the Procedure webhook and Schedule reviewed starts, and L-18, have
  no dedicated regression test. The Flow webhook path, and the Procedure
  run-time target checks they share, are tested.
- **F9 (Info):** IAM group managers adding members to groups that grant
  more than they hold is unchanged.
