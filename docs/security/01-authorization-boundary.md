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

## Not covered here (follow-ups)

- A restore test (`POST /api/backup-snapshots/{id}/restore-test`) runs the policy's
  `check` hooks on the server it names. When a right raises the request, that server
  is now checked for execute, but not yet for Terminal.
