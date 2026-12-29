# 1. Authorization boundary

Fixes audit findings **H1** and **H2**, and the Mediums "rights raise to admin without
checking the servers a request names" and "Kubernetes trusts the raised role".

## Request bodies are read the way handlers read them (H1)

`encoding/json` matches object keys to struct fields case-insensitively (Unicode
simple folding, so `ſ` matches `s`), and the last duplicate wins. `authorize` read
only the exact key `environmentId`, so `{"environmentId":"A","EnvironmentId":"B"}`
was checked against server A and ran on server B.

- `platform.Decode` refuses a body in which any object, at any depth, names two keys
  that are equal under `bytes.EqualFold` (400 "Request body names a field more than
  once").
- `authorize` refuses such a body for every non-administrator request before any
  check, so handlers that decode on their own are covered too.
- The authorize-side body reader folds keys (`platform.FoldKey`), so the server
  references (`environmentId`, `targetEnvironmentId`, `serverId`, `environmentIds`,
  `environments`) and `workspaceId` are found in any letter case. This covers the
  step-3 raised-request check, `createsOnServer` and workspace creates.

## Server endpoint, credentials and restrictions need a real administrator (H2)

`PUT /api/environments/{id}` and `PUT /api/environments/{id}/security` are
**no-delegation** operations: permissions, rights (including Infrastructure
administration) and workspace roles never raise them. `serveAs` refuses them with 403,
and the handlers refuse any request that carries a delegation as a second check. Adding a
server (`POST /api/environments`) can still be delegated.

A `unix:` endpoint is Core's own engine. Only a super administrator can create a
server with one or change a server's endpoint to one. Other administrators can still
edit a server that already uses one, as long as they leave its endpoint unchanged.

## Rights check the servers a request names

A request raised by a right now gets the same check as one raised by a resource
permission: the person needs execute on every server the body names. Infrastructure
administration is exempt, because it already covers every server.

Saving a backup policy with command hooks (`POST /api/backup-policies`,
`PUT /api/backup-policies/{id}` with a non-empty `hooks`) needs **execute with
Terminal** on the policy's server whenever the request is raised, whether by the Backup
operations right or by write on the server. Administrators are unaffected.

## Kubernetes uses the person's own role

`authorize` raises Kubernetes requests after checking only read on the cluster, and
the Kubernetes module then applies cluster roles itself. `AccessFor` now starts from
the role recorded in the request's `platform.Delegation`, not from the raised role. A
person who can read a server's logs no longer becomes cluster admin.

## Behaviour changes

- Non-administrators who changed servers through write permissions or Infrastructure
  administration now get 403 for those two operations.
- Holders of a right other than Infrastructure administration need execute on the
  servers their requests name.
- Clients that sent the same key twice, in any letter case, now get 400.

A restore test (`POST /api/backup-snapshots/{id}/restore-test`) runs the policy's
`check` hooks on the server it names. A raised restore test of such a snapshot needs
Terminal on that server too.

## Identity rights never reach administrators (1b)

The Identity administration right raises its holder to administrator for identity
operations. Before this change, each identity handler had to remember to call
`guardAdministrators`, and several did not:

- **F1:** service-account keys could be minted, rotated or revoked for an
  administrator service account.
- **F2:** a trusted JWT issuer could be mapped to an administrator service account.
- **F3:** a sign-in could be moved into a super administrator.

**Central check.** A request raised by any right is refused when its path, query or
body names an administrator principal. That covers a person or service account with
the administrator role, by ID or as `user:<id>`, and a group that grants administrator.
It also covers a body that sets any `…role…` field (including `roles` lists) to
`admin`. If the check itself cannot run, the request is refused.

**Handler guards.** Some operations reach administrators through another ID, or
through data stored earlier and applied later. Each of these handlers now has a guard
as its first statement after the role check, so non-super administrators are covered
too.

| Handler | Guard |
|---|---|
| createServiceKey, rotateServiceKey, revokeServiceKey | `guardAdministrators` on the account |
| saveIssuer | Rules without a role cap are pinned to the account's current role. A rule with the administrator role needs a super administrator who is not delegated. Raising an account's role pins its uncapped rules at the old role. |
| adminMoveIdentity | `guardAdministrators` on both accounts |
| saveProvider (PUT), saveMapping, removeMapping, restoreMappings, reconcileMappings, syncDirectoryHTTP, applyRenames | `guardProvider`: if the provider signs in an administrator, only a super administrator who is not delegated may proceed |
| restoreMappings | Rules targeting a group that grants administrator go back to pending |
| approveMapping | A super administrator (pending rules grant administrator) |
| decideElevation | A delegated request cannot approve an elevation to administrator |
| saveConnector, rotateConnector | `guardConnector`: if the connector provisions an administrator or a group that grants administrator, only a super administrator may proceed. Pointing a connector at a provider uses `guardProvider`. |
| applyMigration, rollbackMigration | `guardAdministrators` on each account |
| closeReview | `guardAdministrators` on each revoked account |
| revokeSession, revokeUserSessions, setOwner, setUserEmail | `guardAdministrators` on the account |
| setUsername | `guardAdministrators` on the account, and on the deleted account whose name it takes |
| saveMail | A super administrator, because mail carries administrators' reset links |

## Not covered here (follow-ups)

- `removeIssuer` and issuer revocations can end the federated keys of an
  administrator service account (low impact: a denial of service).
- Editing the name or managers of a group that grants administrator, and groups that
  hold the Identity administration or Authentication policy templates, are not
  treated as administrator principals.
- Issuer rules saved before this change without a role cap still follow their
  account's role until they are saved again or the account's role changes.
