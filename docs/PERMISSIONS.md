# Permissions and roles

Every account has an instance role: **viewer**, **operator** or **administrator**. Groups, resource permissions, rights and role templates refine that: they give people more on particular resources and features, and in resource mode they decide which servers, stacks and other resources people who are not administrators can reach at all. Administrators manage them under **Security & access → Identity & access → Groups & permissions**.

Everything here is enforced on the server, once per request, before any module runs: browser sessions, API keys, Action run tokens, the CLI and WebSockets go through the same decision.

## Groups

A group (team) holds people. Each membership records where it comes from:

| Source | Changed by |
| --- | --- |
| Manual | Administrators and the group's **managers** (people named on the group, who need not be administrators) |
| `provider:<id>` | [Role mappings](AUTHENTICATION.md) of a sign-in or directory provider, at sign-in and synchronization |
| `scim:<id>` | A SCIM client |

Each source changes only its own memberships: removing a provider-managed membership by hand is refused, and a manual membership is never removed by a provider.

- **Instance role.** A group can carry a role. Members get at least that role while they belong to it; the role is then owned by the group (`group:<id>`), like a provider-granted role, so it falls back (to the next group's role, or viewer) when they leave. A role set by hand or by a provider is never lowered by a group, and the last active administrator is always kept. Groups that grant administrator are created, changed and filled only by super administrators, and provider rules that add people to them need `allowAdmin` and a second administrator's approval.
- **Everyone** is a group every account belongs to. It cannot be removed or given a role; its permissions and role templates are the **default permissions** for all people.
- **Managers** add and remove manual members of their groups. They never add themselves, and cannot change groups that grant administrator.

## Resource permissions

A permission gives a person or a group a **level** on resources of one kind:

| Level | Allows |
| --- | --- |
| **Read** | Reading the resource and its details |
| **Execute** | Read, and running it: deploy, start, stop, restart, pull, build, run, test |
| **Write** | Execute, and changing or deleting it |

It names its resources as:

- one resource, by ID;
- every resource of the kind, `*` (a type-wide permission);
- the resources whose name (or ID) matches a regular expression, `re:^prod-`.

| Kind | Covers |
| --- | --- |
| Servers | The server, its containers, images, networks, volumes, host details and terminals |
| Compose stacks | The stack and its logs |
| Builds, Git repositories, checkouts, Procedures, registries, backup policies | The resource and its runs |

Servers and stacks also have **specific permissions**, needed on top of the level:

| Permission | Allows |
| --- | --- |
| Logs | Container, service and pod logs (read level) |
| Inspect | Docker inspections and image history (read level) |
| Processes | A container's process list (`docker top`, read level) |
| Terminal | Opening terminals and one-off commands, and attaching to your own terminals (execute level) |
| Attach | Attaching to other people's terminals on the server (execute level) |

Permissions can expire. Several permissions on the same resource add up: the highest level and every specific permission count.

### What a permission allows

When an operation acts on one resource (its path names the resource, or for terminals, the terminal's server), the person's level there is compared with what the operation needs: read for reads, execute for runs, write for everything else. Host file contents, container definitions, host updates and Compose sources need write. When it is enough, the request runs with the role the operation needs (for logs and inspections, the role chosen in Settings): a viewer with execute on one stack can deploy that stack, and nothing else. The request is marked as raised:

- the audit trail records the permission that allowed it and the person's own role;
- a raised request never reveals masked environment values;
- executions it queues record the permission, and Jobs checks it again when they start, so revoking a permission stops queued work too;
- if the body names a server (`environmentId`), the person needs execute there as well, so a stack cannot be pointed at a server they cannot run things on.

Creating a stack, checkout or backup policy needs write on the server the body names; opening a terminal needs execute and Terminal there.

Lists of servers, stacks, builds, repositories, checkouts, Procedures, registries, backup policies and terminals, and the resource catalog and search, are filtered to what the person may read when the permission opened the list or in resource mode.

## Modes

**Roles mode** (the default) keeps roles as they were: viewers and operators reach every resource their role allows, and permissions add to it.

**Resource mode** makes permissions the boundary for people who are not administrators: without a permission on a resource (directly, through a group, Everyone or a role template), they cannot reach it, even when their role would allow the operation. Operations that do not act on one of the resource kinds keep their role rules.

**Transparent mode** (with resource mode) lets everyone read every resource; running and changing them still need permissions.

API keys whose role is below their account's role are never raised by permissions; keys at the account's role carry its permissions.

## Rights

Rights grant features rather than resources:

| Right | Covers |
| --- | --- |
| Identity administration | Users, groups, permissions, role templates, providers, mappings, invitations, reviews and sessions. Never makes administrators or super administrators, never changes the authentication policy, and never grants its holder more. |
| Infrastructure administration | Servers, agents, enrollment keys, hosts and their updates, clusters, Proxmox, registries, monitoring, fleets and certificates |
| Deployment operations | Reading and running stacks, containers, builds, checkouts, repositories and Procedures, without changing their definitions |
| Security analysis | Vulnerability findings, scans, triage, exceptions and reports |
| Backup operations | Backup policies, repositories, snapshots, holds, checks and restore tests |
| Auditing | Reading, verifying and exporting the [audit trail](AUDIT.md) and service logs |
| Worker management | Worker groups, tokens and events |
| Read instance settings | General, HTTPS, telemetry, terminal, job, audit and permission settings, read-only |
| Create servers | Adding servers, enrollment keys and clusters |
| Create builds | Adding image builds |

Five rights are **separated from administration**: destructive restores, backup deletion, recovery-material export (backup downloads and repository passwords), remediation approval (reviewing and running vulnerability remediation plans) and the authentication policy. With **Separate duties** on, administrators need these rights too; super administrators keep them so nobody is locked out. Nobody but a super administrator gives themselves a separated right.

## Role templates

A role template bundles rights and permissions, and is assigned to people and groups (until an optional expiry). The built-in templates are:

| Template | Gives |
| --- | --- |
| Identity administrator | Identity administration |
| Infrastructure administrator | Infrastructure administration, create servers and builds; write on every server with inspect, logs and processes |
| Deployment operator | Deployment operations; execute on every server (with logs), stack (with logs), build and Procedure |
| Security analyst | Security analysis and auditing |
| Backup operator | Backup operations |
| Auditor | Auditing |
| DevOps | Auditing, worker management and read instance settings |

Built-in templates cannot be changed or removed; custom templates can combine any rights and up to 50 permissions. Templates with identity administration or the authentication policy are created, changed and assigned only by super administrators.

## Super administrators

Super administrators are administrators who alone can:

- make someone an administrator (creating one, changing a role to administrator, or a group that grants it);
- change, suspend, disable, delete, offboard, reset the factors of or set the emergency status of another administrator;
- make or unmake super administrators;
- hand out identity administration and the authentication policy.

The first account is a super administrator. When an installation upgrades, its administrators become super administrators if none exists. At least one active super administrator always remains, and `wmi admin promote` on Core makes an account an active super administrator when none is left. Super administrators keep separated rights when duties are separated.

**DevOps** is a switch on a person's page that assigns the built-in DevOps template: settings, the audit trail and service logs read-only, and worker management, without administering the instance.

## Who can do what

- A person's page lists their groups (with where each membership comes from), every permission and right with its source and expiry, and the super administrator and DevOps switches. `GET /api/iam/users/me/effective` gives anyone their own.
- `GET /api/iam/access?kind=server&id=…` lists everyone who can reach one resource, their level, specific permissions and where each comes from.
- Every change to groups, members, permissions, templates, assignments and settings is audited with before and after values, and rotates the session tokens of the people it reaches (not the person making it).

## API

| Operation | Purpose |
| --- | --- |
| `GET`/`PUT /api/iam/settings` | Mode, transparent mode, separation of duties |
| `GET /api/iam/catalog` | Kinds, levels, specific permissions and rights |
| `GET`/`POST /api/iam/groups`, `PUT`/`DELETE …/{id}` | Groups |
| `GET …/{id}/members`, `PUT`/`DELETE …/{id}/members/{user}` | Manual members |
| `GET`/`POST /api/iam/permissions`, `DELETE …/{id}` | Permissions |
| `GET`/`POST /api/iam/roles`, `PUT`/`DELETE …/{id}`, `POST …/{id}/assignments`, `DELETE …/{id}/assignments/{principal}` | Role templates |
| `PUT /api/iam/users/{id}/super-admin`, `PUT …/devops`, `GET …/effective` | People |
| `GET /api/iam/access` | Who can reach a resource |

These need a browser session (not an API key) and, for changes, a sign-in within five minutes.

## Limits

- Resource kinds are those listed above. Workspace items (Actions, Flows, apps, Procedures and Schedules in workspaces) follow their [workspace roles and folder and item permissions](WORKSPACES.md#who-can-do-what); Procedures take the higher of both.
- A raised request checks the servers its body names in `environmentId`, `environmentIds` and `serverId`; other references are checked by the module as for an administrator.
- Background work that runs as a saved owner (Schedules, automation, fleets) still needs that owner to be an administrator.
