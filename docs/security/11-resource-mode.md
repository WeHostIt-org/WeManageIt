# 11. Resource-mode scoping and live sockets

Fixes the authorization Mediums and Lows from the 2026-10-20 audit that are not
workstream 1's: aggregate endpoints that leaked inventory in resource mode,
bulk and collection operations without per-item checks, terminals and consoles
that outlived the access that opened them, operation matching, Kubernetes
consoles, MCP tool calls and edge job runs.

## Aggregate endpoints follow resource mode

Auth gives every request it lets through the person's *Reach*
(`platform.Reaching(r, level)`): in resource mode a non-administrator reaches
only what their permissions allow; administrators, requests a right covers and
everyone in roles mode reach everything, as before. These endpoints now filter
through it:

| Endpoint | Scoped by |
|---|---|
| `GET /api/resources` | Items, kind counts, total and the tag list follow the person's server (and other catalogued kind) permissions. |
| `GET /api/search` | Catalog matches as above; stack services and containers by the server they run on. Containers of other servers are not searched, so their names no longer appear under `unreachable`. |
| `GET /api/monitoring`, `/history`, `/alerts` | Server read. |
| `GET /api/agents` | Server read. |
| `GET /api/image-updates` | Images, policies, decisions and events by server (events about no server stay); `risky` counts the shown images. |
| `GET /api/uptime/metrics`, `/overview` | Monitor read; the overview's counts, attention list, 24-hour uptime and maintenance windows cover only those monitors. |
| `GET /api/uptime/maintenance` | Windows that silence a monitor the person may read, showing only those monitors. |
| `GET /api/alerts` | The alert's server, and its stack, swarm or monitor; alerts about Core itself stay. |
| `GET /api/terminals` | The person's own terminals and those on servers where they may attach. |

## Bulk and collection operations check every item

For non-administrators in resource mode:

- `POST /api/uptime/monitors/bulk` pause and resume need execute on every monitor named.
- Maintenance windows (create, update, delete) need execute on every monitor the
  window silences, before and after the change.
- Incidents (open, update, delete) need write on every status page and execute on
  every monitor they name, before and after the change.

A refused request changes nothing and answers 403.

## Live terminals and consoles close when access goes

Terminal sessions, browsers attached to them, Kubernetes consoles and the
sockets agents serve terminals over are kept in a registry
(`platform.Registry`). Every 30 seconds each is re-checked:

- its person is active and still holds what opened it: the permission that
  raised the request (for example `server:<id>:execute:terminal`), or their role
  (an active elevation counts, an ended one does not);
- its own conditions: terminals of that kind are still enabled, the server still
  allows terminals (DenyTerminals), the Kubernetes role still allows exec in the
  namespace, the agent is not revoked.

A socket that fails closes with the reason. Revoking an agent closes its
terminals at once. Suspension, offboarding and the end of an elevation still
close terminals immediately, as before.

Terminals record their owner's user ID (`ownerId` in the API); the owner's
terminal permission is matched by ID, so a renamed and reused username does not
inherit someone else's terminal.

## Operation matching

- Authorize picks the most specific catalog entry for a request, as the router
  does: at the first segment where two entries differ, a literal beats a
  parameter, which beats a trailing `{rest...}`. Catalog order no longer
  matters, and a test checks that every entry resolves to itself.
- HEAD requests are authorized as the GET operation the router serves them with.
- Paths are matched escaped, segment by segment: `%2F` no longer splits a
  segment and skips authorization.
- In resource mode, an `/api/` call the catalog does not know is refused to
  non-administrators instead of being left to role checks.

## Kubernetes

- Opening and connecting a pod console needs execute and the Terminal permission
  on the cluster (as container consoles do), in resource mode and when a
  permission raises the request.
- WebSocket upgrades through the Kubernetes API proxy must come from Core's own
  origin, as Core's other sockets must. kubectl, which authenticates with a
  bearer key and sends no Origin, is not affected.

## MCP and edge job runs

- MCP tool calls run through authorization and the per-operation audit trail,
  as the same API calls made directly do, with the client's own role.
- `GET /api/fleets/edge-jobs/{id}/runs` needs the same access as the job:
  operator access to every server it targets.

## API changes

- `Info` (terminals) gains `ownerId`.
- `GET /api/fleets/edge-jobs/{id}/runs` answers 403 where it used to return a
  filtered list, and 404 for an unknown job.
- The filtered endpoints above return less in resource mode; shapes are unchanged.
- In resource mode, non-administrators get 403 for uncatalogued `/api/` paths,
  and for HEAD and `%2F` requests that used to skip authorization.
- Kubernetes console endpoints (`POST …/kubernetes/namespaces/{ns}/pods/{pod}/exec`,
  `GET …/kubernetes/exec/{ticket}`) need the Terminal permission for non-administrators in resource mode.
