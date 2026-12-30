# Management API

JSON over same-origin HTTP. Prefix: `/api`. All mutating requests need `X-WMI-Request: 1` and JSON content type. Browser Origin, when present, must match Host. Authentication uses the `wmi_session` HttpOnly cookie. Public authentication routes are listed below; all other API routes require an active account. Bearer API keys can access resource routes but cannot manage identity/security. Logout is harmless without a session. The Access column gives the instance role a route needs; [groups and resource permissions](PERMISSIONS.md) can give people more on particular resources and, in resource mode, limit which resources others reach.

This table covers the core routes. Every route, with its role, parameters and responses, is in the [OpenAPI contract](openapi.json); the sections below and [Other modules](#other-modules) point to each feature's own documentation.

| Method and path | Access | Purpose |
|---|---|---|
| GET /auth/status | Public | Whether setup is required, and the [edition](EDITIONS.md) Core runs: `edition`, `product`, `family` and `modules` |
| POST /auth/setup | Setup token | First administrator: username, password, setupToken |
| POST /auth/login | Public, rate limited | Username and password |
| POST /auth/logout | Session | Revoke current session |
| GET /me | Any user | Current identity |
| POST /me/password | Any user | Current password and new password; revokes all sessions |
| GET, POST /users | Admin (browser session) | List/create users; creating needs a recent sign-in |
| GET /environments | Any user | Environment metadata, never credentials |
| POST /environments | Admin | Name, endpoint, tags, optional tls {ca, certificate, key} |
| PUT, DELETE /environments/{id} | Admin | Edit/forget environment |
| GET /environments/{id}/health | Any user | Engine metadata and counts |
| GET /environments/{id}/containers | Any user | Container inventory |
| POST /environments/{id}/containers | Admin | Queue creation with optional pull/start; 202 Job + Location |
| GET /environments/{id}/containers/{container}/definition | Admin | Editable configuration and revision; may expose secrets |
| POST /environments/{id}/containers/{container}/replace | Admin | Queue reviewed replacement with revision and confirm; 202 Job + Location |
| POST /environments/{id}/containers/review, /environments/{id}/containers/{container}/replace/review | Admin | What creating or replacing would do; only reads ([Reviews](#reviews)) |
| POST /environments/{id}/containers/{container}/{action} | Operator/admin | start, stop, restart, pause, unpause; remove requires admin + setting |
| GET /environments/{id}/containers/{container}/logs | Operator/admin | Last 500 log lines |
| GET /environments/{id}/containers/{container}/inspect | Admin | Raw inspection; may expose secrets |
| POST /environments/{id}/images/pull | Admin | Queue public image pull; 202 Job + Location |
| GET /monitoring, /monitoring/history?range=, /monitoring/alerts | Any user | Server metrics, bucketed history (1h–30d) and threshold alerts |
| GET /infrastructure/overview | Any user | Servers with live usage and agents, infrastructure warnings and alerts, counts; keeps live sampling on while polled |
| GET, PUT /monitoring/settings | Any user / Admin | Collection interval (15–3600 s) and retention (1–365 days) |
| PUT /monitoring/{id}/thresholds | Admin | Per-server CPU/memory/disk warning and critical percentages |
| GET /environments/{id}/host | Any user | Host/engine details, plugins and host-management status |
| PUT /environments/{id}/host/settings | Admin | Enable/disable host management (agent servers only) |
| GET /environments/{id}/host/devices, /host/disks | Admin | PCI devices and physical disks; requires host management |
| GET /environments/{id}/host/files?path=, /host/files/content?path=, /host/files/download?path= | Admin | Directory listing, audited file read (8 MiB) and audited download (no limit through the file channel); requires host management |
| GET, PUT /environments/{id}/host/files/settings | Admin | Allow File Changes (turning it on needs step-up) |
| PUT /environments/{id}/host/files/content?path=; POST /environments/{id}/host/files/change; POST /environments/{id}/host/files/uploads, PATCH /uploads/{upload}?offset=, POST /uploads/{upload}/commit | Admin | Upload or save a file (no limit through the file channel, 64 MiB otherwise; resumable uploads; `expect` refuses stale edits, 409) and mkdir, rename, delete or chmod; requires host management and Allow File Changes; audited ([FILES.md](FILES.md)) |
| GET, POST /ssh-servers; GET, PUT, DELETE /ssh-servers/{id} | Admin | SSH Servers reached over SFTP with an SSH Credential |
| GET /ssh-servers/{id}/files, /files/content, /files/download; PUT /ssh-servers/{id}/files/content; POST /ssh-servers/{id}/files/change | Admin | Browse, download (64 MiB) and change an SSH Server's files over SFTP; audited |
| GET, POST /actions; GET, PUT, DELETE /actions/{id} | Admin | TypeScript Actions (versioned; scripts encrypted) |
| POST /actions/{id}/run; GET /actions/{id}/runs; GET /actions/{id}/runs/{job}/result; GET /actions/runtime | Admin | Queue a run of the deployed version (202 Job, 400 for invalid inputs), list runs, read a run's result, read editor declarations, runtimes and the Deno version |
| POST /actions/import/windmill | Admin | Read a `wmill sync pull` folder's scripts as Action definitions with warnings, for creating; nothing is saved |
| POST /actions/infer; PUT, DELETE /actions/{id}/draft; POST /actions/{id}/test; POST /actions/{id}/deploy; GET /actions/{id}/versions[/{version}] | Admin | Read a script's inputs, save or discard the shared draft, test it (202 Job), deploy it with a message (409 when stale), version history |
| POST /action-dependencies; GET /action-dependencies/locks/{key} | Admin | An Action's dependencies, shared modules and lock; resolve or refresh queue resolving (Job) |
| GET, PUT /action-dependencies/settings; GET, POST /action-dependency-sets; PUT, DELETE /action-dependency-sets/{id} | Admin | Private registries, the dependency cache and S3 copies, and workspace dependency sets |
| GET /action-dependencies/caches; DELETE /action-dependencies/caches/{environment}/{key} | Admin | Cache volumes with installed packages on servers |
| POST /action-codebases; GET /action-codebases/{hash} | Admin | Upload a codebase (.tar.gz body, up to 50 MiB) and read its files |
| GET, POST /flows; GET, PUT, DELETE /flows/{id}; GET /flows/{id}/openflow; POST /flows/openflow; POST /flows/check; GET /flows/languages | Admin | [Flows](FLOWS.md) in the OpenFlow format: versioned, checked and resolved on save (400 lists the problems), exported and imported as JSON or YAML |
| POST /flows/{id}/run; POST /flows/test; POST /flows/{id}/call; GET /flows/{id}/runs; GET /flow-runs/{job} | Admin | Run the saved version or test a definition (202 Job), run and wait for the result or early result, list runs, read a run's steps and results |
| POST /actions/{id}/call | Admin | Run the deployed version and wait up to 300 seconds: 200 with the result, or 202 with the job while it runs. For a durable workflow, waits for the whole run and returns `workflowRunId` |
| GET, POST /connection-resources; GET, PUT, DELETE /connection-resources/{id}; POST /connection-resources/{id}/test; GET /connection-resources/value; GET, POST /resource-types; PUT, DELETE /resource-types/{id}; GET, POST /workspaces/{id}/encryption-key | Workspace members by role | [Connection resources](AUTOMATION-RESOURCES.md) and their types; secret values are never returned, and resolution answers only running Actions |
| GET /credentials; GET /credentials/{id}; POST /credentials/{id}/oauth/start; POST /credentials/{id}/oauth/disconnect | Workspace members by role | [Credentials](CREDENTIALS.md) for Flow nodes and their OAuth2 sign-in; secrets and tokens are never returned |
| GET, POST /apps; GET, PUT, DELETE /apps/{id}; POST /apps/{id}/deploy; POST /apps/{id}/preview; GET /apps/{id}/builds; POST /apps/{id}/backends/{name}/test; POST /apps/types; GET /apps/templates; GET, PUT /apps/settings | Admin | [Apps](APPS.md): files, builds, previews and deploys, typed declarations, local development and anonymous publishing |
| GET /approvals; GET /approvals/{id}; POST /approvals/{id}/approve; POST /approvals/{id}/reject | User | [Approvals](APPROVALS.md) that workflows and Flows wait for, in your workspaces; answer one when you may |
| GET, POST /workspaces/{id}/groups; PUT, DELETE /workspaces/{id}/groups/{group} | User | Workspace groups; workspace admins and administrators manage them |
| GET, POST /http-routes; GET, PUT, DELETE /http-routes/{id}; POST /http-routes/{id}/secret; GET, PUT /http-routes/{id}/files; GET, POST /webhook-tokens; DELETE /webhook-tokens/{id} | Admin | [HTTP routes](HTTP-ROUTES.md) under /r, static files, signing secrets and scoped webhook tokens |
| GET /jobs/{id}/events; GET /flow-runs/{job}/events; POST /flow-runs/{job}/cancel | Admin | Server-sent events of an execution or Flow run; cancel a Flow run, waiting or running |
| GET /schedules/timeline | Admin | Past and upcoming occurrences of every Schedule, in time order |
| GET /actions/{id}/workflow-runs; GET /workflow-runs/{id}; POST /workflow-runs/{id}/cancel | Admin | [Durable workflow](ACTIONS.md#durable-workflows) runs: list them, read one with every call, cancel one (409 when it ended) |
| GET /environments/{id}/images; GET .../images/{image}/inspect, .../history | Viewer (list); Admin (inspect, layers) | Local images with usage counts; raw inspection; layer history |
| DELETE /environments/{id}/images/{image}; POST .../images/prune; POST .../images/updates | Admin (remove, prune); Operator (updates) | Remove or untag; prune dangling or unused images (202 Job); compare local digests with registries |
| GET /environments/{id}/kubernetes; POST /kubeconfig/contexts, /kubeconfig/import | Viewer (overview); Admin (import) | Kubernetes cluster overview; list and import kubeconfig contexts |
| GET /swarms, /swarms/{id}, /swarms/{id}/health, /swarms/{id}/nodes, /swarms/{id}/services, /swarms/{id}/tasks; POST /swarms, /swarms/{id}/services; PUT, DELETE /swarms/{id}, /swarms/{id}/services/{service}; GET /swarms/{id}/join; PUT, DELETE /swarms/{id}/nodes/{node}; POST /swarms/{id}/services/{service}/scale, /restart, /rollback; POST /swarms/{id}/services/from-container; GET, POST /swarms/{id}/stacks; GET, DELETE /swarms/{id}/stacks/{stack}; GET, POST /swarms/{id}/configs and /secrets; GET, PUT, DELETE …/{object}; POST …/{object}/rotate; GET, POST /swarms/{id}/networks, /volumes; GET, DELETE …/networks/{network}; PUT, DELETE …/volumes/{volume} | Viewer (read; never secret data); Operator (service logs, scale, restart, roll back); Admin (connect, change, nodes, join tokens, services, stacks, configs, secrets, networks, volumes) | Docker Swarms through their manager servers; see [SWARM.md](SWARM.md) |
| POST /agents/{id}/wake | Operator | Ask an asynchronous server to stay connected after its next check-in |
| GET /gitops/automations; PUT, DELETE /gitops/automations/{kind}/{id}; POST .../run | Admin | GitOps automation for repositories and Resource Syncs: polling, reconciliation, automatic apply, change windows, Git-only locks; run now (202 Job) |
| GET, POST /registries; PUT, DELETE /registries/{id} | Admin | Container registry credentials (versioned; secrets write-only or read from a file on Core), scoped to all or chosen environments |
| POST /registries/{id}/test; GET /registries/{id}/repositories; GET /registries/{id}/tags | Admin | Sign in to a registry from Core; list repositories and tags |
| GET, POST /terminals; GET, DELETE /terminals/{id} | Admin | Persistent server and container terminal sessions (in Core memory) |
| GET /terminals/{id}/attach | Admin | WebSocket (`wmi.terminal.v1`): scrollback, live output, keystrokes and resize; several viewers may attach |
| POST /terminals/{id}/execute; GET, PUT /terminals/settings | Admin | Run one command line in a session and return output and exit status; enable or disable terminal kinds, default shell, idle timeout |
| GET, POST /stacks | Admin | List/create definitions |
| PUT /stacks/{id} | Admin | Change definition; name/environment are immutable |
| DELETE /stacks/{id} | Admin | Forget definition, preserving workloads |
| POST /stacks/{id}/relocate/preview | Admin | What moving the Stack into its Server's projects directory would do; changes nothing |
| POST /stacks/{id}/relocate | Admin | Queue the move (`version`, `checksums`, `keepStopped`); 202 Job + Location |
| DELETE /stacks/{id}/relocate/old-directory | Admin with write access to the Server | Queue deleting the directory a moved Stack left (`path`, exactly as recorded); 202 Job + Location |
| POST /stacks/{id}/{action} | Admin | Queue validate, deploy, start, stop, restart, pull, down; 202 Job + Location |
| GET /jobs | Admin | History, optional state and before cursor; 50 items + nextCursor |
| GET /jobs/groups | Admin | Executions of the last 7 days (or since `from`) by job and target, current failures first; limit and offset |
| GET /jobs/{id} | Admin | Status, timestamps, actor, interrupted/cancel flags, decrypted bounded output |
| POST /jobs/{id}/cancel | Admin | Cancel pending work or request cancellation of running work; 409 if terminal |
| GET, PUT /jobs/settings | Admin | concurrency (1–32), timeoutMinutes (1–1440), retentionDays and problemRetentionDays (0–3650; 0 keeps runs forever), coreTags, paused |
| GET /settings | Any user | Workspace settings |
| PUT /settings | Admin | instanceName (up to 80 characters), refreshSeconds (5–300), allowContainerRemoval, logsRole and inspectRole (viewer, operator or admin), maskEnvironment, quickAccessLimit (10–1000; 0 is 100), and for the [background health check](LIVE-UPDATES.md#environment-health) healthTimeoutSeconds (2–30; 0 is 5), healthRetrySeconds (10–600; 0 is 30) and healthRetryMaxSeconds (30–3600; 0 is 300) |
| GET /audit | Admin | Activity history, newest first: 200 per page (`limit` 1–500), `before` cursor and filters; see [AUDIT.md](AUDIT.md) |

Container creation/replacement, Compose and image-pull responses are asynchronous: HTTP 202 means accepted, not completed. Poll the returned job at `/api/jobs/{id}`. Its state is pending, running, succeeded, failed, or cancelled. A failed job with interrupted=true requires review before retrying. Duplicate active jobs for the same resource return 409. Clients must not blindly retry a submission after a network failure; inspect execution history first.

Errors are `{ "error": "message", "request_id": "…" }`. Every response carries an `X-Request-ID` header, and `request_id` repeats it in errors: quote it when reporting a problem, and an administrator finds the matching lines in Core's log ([Core's own log](LOGS.md#cores-own-log)). A request may bring its own `X-Request-ID` (8–64 letters, digits, `-` or `_`, such as one a reverse proxy sets); Core keeps it, and replaces anything else with an ID of its own. Typical statuses: 400 invalid input, 401 unauthenticated, 403 forbidden, 404 unknown resource, 409 conflict, 429 login rate limit, 502 engine/Compose failure. See [Health probes](#health-probes).

### Request timing

Every `/api/` response also carries a `Server-Timing` header, which browsers show in their network panel, so a slow request can be read without access to the server:

```
Server-Timing: total;desc="Total";dur=412.6, db;desc="Database";dur=3.1, cache;desc="Cache";dur=0.4, agent;desc="Agent";dur=405.2
```

Times are milliseconds. `total` runs until the answer begins. `db` is PostgreSQL, with the wait for a connection; `cache` is Valkey; `agent` is waiting for a Server's engine or a cluster, directly or through its agent. A part the request did not use is left out, and work done at the same time counts once. Without a signed-in person only `total` is sent, in whole milliseconds. A standby Core passes on what the active Core measured and adds `forwarded`, its own total.

### Environment health

`GET /api/environments/{id}/health` answers 502 or 503 while the Server or cluster cannot be read. With `?wait=<seconds>` (1–30) it always answers 200 within that time, and says in the body what it found:

| Field | Meaning |
|---|---|
| `state` | `connected`, or `unreachable` when the environment could not be read or did not answer in time |
| `error` | Why it could not be read |
| `stale` | `true` when the other fields are the last known facts, from before it stopped answering. Without known facts they are left out |
| `checkedAt` | When the facts were read from the environment |

Core goes on reading an environment that did not answer in time, so a later request finds its answer. The web app reads health this way ([Environment health](LIVE-UPDATES.md#environment-health)).

### Client errors

`POST /api/client-errors` is how the web app and WeManageIt Desktop report errors they catch, such as a page that crashed. The body is `{"message", "stack", "component_stack", "url", "user_agent", "app_version"}`, every field an optional string; Core writes it to its log as one `Client error` warning with the person's user ID and the request ID, answers 204 and stores nothing else. Fields are cut to their limits rather than refused, line breaks and control characters are removed so a report cannot pass for other log lines, and `url` loses its query string and fragment. It needs a browser or desktop session (API keys are refused), bodies over 16 KB answer 413, and each person may send 10 reports at once, then one every six seconds (429 beyond that). See [Core's own log](LOGS.md#cores-own-log).

### API contract

The complete management contract is [openapi.json](openapi.json), also served at authenticated `GET /api/openapi.json`. Open **Integrations → API** in the app for interactive documentation and requests. `GET /api/ws` supports the `wmi.v1` resource RPC and job snapshot protocol. See [API integration](API-INTEGRATION.md) for bearer keys, examples, limits, proxy setup, contract maintenance and verification. The existing `/api` prefix is retained. Execution history, activity, the resource catalog (`GET /api/resources`) and containers (`GET /api/environments/{id}/containers/page`) are paged on the server; `GET /api/search` and `GET /api/summary` serve global search and the dashboard. See [RESOURCES.md](RESOURCES.md) and [SEARCH.md](SEARCH.md). Official client libraries are described in [CLIENTS.md](CLIENTS.md).

Container input, revision/confirmation semantics, replacement recovery and supported scope are documented in [CONTAINERS.md](CONTAINERS.md). Container creation changed from synchronous 201 to asynchronous 202.

## Status

`/api/uptime/monitors` holds uptime monitors (settings in `spec` with Uptime Kuma's field names; secrets never returned; replaced whole with the current `version`, 409 when stale), with `POST /api/uptime/monitors/{id}/{action}` to pause, resume, check now, set a manual state, clone or replace a push token, and `/beats`, `/stats?range=` and `/events` for history. Tags, proxies, maintenance windows and settings sit beside them under `/api/uptime/`. Services push to `/api/push/{token}` without signing in, as with Uptime Kuma. See [Status](STATUS.md).

## Web views

`/api/web-views/boards` keeps each person's own boards of embedded pages (replaced whole with the current `version`; 409 when stale), `PUT /api/web-views/board-order` orders them, `POST /api/web-views/probe` checks a page's framing, title and icon from Core, and `/api/web-views/settings` is the embed policy (changed by administrators). `GET /api/environments/{id}/web-apps` finds a server's container web interfaces (read access to the server) and `PUT /api/environments/{id}/web-address` sets the address browsers reach it at (write access). See [Web views](WEB-VIEWS.md).

## File sharing

`/api/file-shares` holds shares of servers' folders, disks and Docker volumes (`POST` to create, `PUT` with the current `version` to change, 409 when stale; `/archive` and `/restore`; `/confirm-mount` after a disk changed; `/usage` to read or measure usage), `GET /api/file-shares/sources?environment=` lists a server's mounts and volumes for a new share, and `/api/file-shares/{id}/grants` grants and revokes access (`principal` user, group or directory-group; `level` read, upload, write or manage; optional `expiresAt`, `allowCidrs` and `protocols`). `GET /api/file-shares/{id}/activity` pages a share's transfers and refusals (`before` cursor), and `GET /api/file-sharing/summary` counts. `/api/share-users` lists and creates Share Users (`source` local with `passwordMode` invite, generate, set or none; ldap with `providerId` and `directoryUsername`; sso with `providerId` and `email`, which creates an invitation), and `…/{id}` reads and changes one (`PUT`), with `/suspend`, `/resume`, `/invite`, `/password` and `/secrets` (file access passwords and SSH keys; `…/secrets/{secret}/revoke`). A generated password is in the answer only. `GET|POST /api/me/file-access` and `POST /api/me/file-access/{secret}/revoke` manage your own file access password and keys (a recent sign-in is needed to add one). A Share User's session answers 403 everywhere else in `/api/` except their own account routes, and `GET /api/me` says `kind: share` and `home: /files/`. Holders of the `files.share` right manage every share; a Manage grant reaches its share's grants and Activity. Administrators read and change the protocol servers with `GET /api/file-protocols` and `PUT /api/file-protocols/{protocol}` (`enabled`, `listen`, `options`, `version`; turning one on needs a recent sign-in) and rotate the SSH host key with `POST /api/file-protocols/sftp/rotate-key`; `GET|PUT /api/file-page` holds the File Share page's title, help text and hostname (`hostname`, `""` to remove; `sameSite` to confirm a name on Core's site), and `POST /api/file-page/domain/verify` checks the hostname's `TXT` record and routing. LAN connectors (administrators): `GET|POST /api/file-connectors`, `GET|PUT /api/file-connectors/{id}` (with `version`) and `GET /api/file-connectors/servers/{environment}` (the agent's `-file-connector` protocols and addresses); `protocol` is `nfs`, `listen` and `allowCidrs` private only, and `identityId` names whose grants it uses. Public links: `GET|POST /api/file-shares/{id}/links` and `POST /api/file-shares/{id}/links/{link}/revoke` (a new link's `url` and `token` are in the answer once); `GET|PUT /api/file-sharing/settings` holds the anonymous access limits. WebDAV (`/dav/`) and links' pages (`/s/…`) are not part of the management API. `PUT /api/file-protocols/ftps` takes `listen` (default `:2121`) and `options.implicitListen`, `passiveStart`, `passiveEnd`, `passiveHost` (IPv4) and `allowPlain` (step-up when turned on). File Connections: `GET|POST /api/file-connections`, `GET|PUT /api/file-connections/{id}` (with `version`), `POST /api/file-connections/{id}/test`, and `GET /api/file-connections/{id}/files?path=` and `…/files/download?path=` to browse; a share with `source: "remote"` names `connectionId` and a folder `path` on it. Transfer Jobs: `GET|POST /api/transfer-jobs`, `GET|PUT /api/transfer-jobs/{id}` (with `version`; 409 once its Flow was edited in the Flow Builder) and `POST /api/transfer-jobs/{id}/run` (`{"dryRun": true}` answers with what would be transferred; otherwise 202 with the queued `runId`). Each job is a Flow named `Transfer: <name>` with a `core.fileTransfer` node. The File Share page uses `/files-api/…` with the same session, which is not part of the contract. See [File sharing](FILE-SHARING.md).

## Client libraries

The TypeScript (`clients/typescript`), Rust (`clients/rust`) and Python (`clients/python`) clients, and the `wmi` CLI's operation list, are generated from this catalog by `go run ./cmd/clients`, and `TestClientsFresh` fails when they are stale. The Terraform provider and Ansible collection under `integrations/` use the API with API keys. See [CLIENTS.md](CLIENTS.md).

## Automation workspaces

`GET /api/workspaces` lists the workspaces you can see, with your role: `owner` for administrators, who have every workspace, or `admin`/`viewer` for members. Workspaces you cannot see answer 404.

- **Workspaces:** administrators create (`POST /api/workspaces`) and delete empty ones; workspace admins update `…/{id}` (current version).
- **Members:** `…/{id}/members` lists members, plus pending invitations for those who manage. `PUT`/`DELETE …/members/{user}` change roles and remove members; members can remove themselves.
- **Invitations:** `POST …/{id}/invitations` invites an existing account by exact `username`. The invitee lists theirs with `GET /api/invitations` and answers `POST /api/invitations/{id}/accept` or `/decline`.
- **Folders:** `…/{id}/folders` lists, creates, updates and deletes (empty) folders, whose `owners` are member IDs.
- **Items:** `GET …/{id}/items` is the catalog, filtered by `kind`, `folder` (an ID or `none`), `tag` and `q`. `GET …/items/{kind}/{item}` reads a definition and its runs, and `GET …/runs/{job}` reads a run's output. `PUT …/items/{kind}/{item}/folder` files an item (workspace admins); `POST …/move` moves it to another workspace (administrators).
- **Trash:** `GET …/{id}/trash` lists deleted items; administrators restore (`POST …/trash/{entry}/restore`) or purge (`DELETE`) them.
- **Search:** `GET /api/workspaces/search?q=` searches content in every visible workspace, or one with `workspace`.
- **Co-editing:** `GET /api/actions/{id}/collaborate` and `GET /api/flows/{id}/collaborate` are the co-editing WebSockets (`wmi.collab.v1`).

Actions, Procedures and Schedules accept `?workspace=` on their lists, and Actions and Procedures accept `workspaceId` when created. A Schedule lives in its Procedure's workspace. Names are unique per workspace, and deleting moves items to the trash. See [WORKSPACES.md](WORKSPACES.md).

## Image updates

`GET /api/image-updates` (everyone) returns the scheduled check's settings, results, automatic update policies and recent events. Administrators save settings (`PUT /api/image-updates/settings`), queue checks (`POST /api/image-updates/check`, 202 Job), turn automatic updates on or off (`PUT /api/image-updates/policies`, `DELETE /api/image-updates/policies/{id}`) and update now (`POST /api/image-updates/apply`, 202 Job). See [IMAGE-UPDATES.md](IMAGE-UPDATES.md).

`GET /api/update-bot` (operators) returns the update proposals' settings and numbers; `/sources`, `/images`, `/rules`, `/ignores`, `/proposals` and `/events` below it list the rest. Administrators add and scan sources, save rules, ignore images, and decide proposals with `POST /api/update-bot/proposals/{id}/apply`, `/close` and `/rollback`: a Git request answers 200 with the proposal, a Stack or container 202 with a Job. See [UPDATE-PROPOSALS.md](UPDATE-PROPOSALS.md).

The [Network Inventory](NETWORK-INVENTORY.md) is under `/api/ipam`. `GET /api/ipam/kinds` lists its kinds of objects and their fields; `/api/ipam/objects/{kind}` lists, adds, changes and deletes them, with `limit` (1,000 at most), `offset`, `q`, `tag`, `status` and `within`. A change sends the `version` it read and gets 409 if someone else changed the object. A delete that others depend on answers 409 with `uses`; repeat it with `?confirm=<name>`. `POST /api/ipam/reservations` takes the next free addresses under a `key`, and the same key and request always answer the same addresses.

### Devices

[Devices](DEVICES.md) are under `/api/devices`. `GET /api/devices` lists those you may read, `GET /api/devices/{id}` adds the inventory, what the agent can do and the policy results, and `POST /api/devices/{id}/refresh` reads the device again, or as soon as it connects (`wanted`). `POST /api/devices/codes` answers an install command that works once. A patch run takes the `digest` of its preview (`POST /api/devices/patch-runs/preview`) and gets 409 if the devices changed since. `POST /api/devices/{id}/assist` asks the person at the device and answers 202: read `GET /api/devices/assist/{session}` until its `status` is `active`, then open a terminal with its `connection` as `connectionId` and the device as `environmentId`.

`GET /api/supply-chain` (everyone signed in) returns the supply chain's settings and numbers; `/components`, `/images`, `/sboms`, `/roots`, `/rules`, `/decisions`, `/licences`, `/licence-exceptions` and `/vex` below it list the rest. Operators hand in component lists (`POST /api/supply-chain/sboms`, made for build pipelines with an API key) and check an image's signatures (`POST /api/supply-chain/images/check`). Administrators save signers, rules, exceptions, statements and settings. See [SUPPLY-CHAIN.md](SUPPLY-CHAIN.md).

`GET` and `PUT /api/registries/settings` (administrators) hold the hosts, besides a registry's own, that may receive its credentials. See [REGISTRIES.md](REGISTRIES.md#secrets).

## Moves

`POST /api/moves/plan` checks moving a stack (`kind: stack`), Git deployment (`git`) or standalone container (`container`) to `destination`: containers, data copied or not, networks, ports, warnings and blockers. `POST /api/moves` (202 Job, 409 with blockers) stops it, recreates it on the destination, copies its data, starts and checks it, then removes or stops the source (`removeSource`). The stack action `create` (`docker compose up --no-start`) supports it. See [MOVES.md](MOVES.md).

## Imports

Administrator routes under `/api/imports`: read Komodo (API key and secret, or resource TOML) or Portainer (access token) into a saved, encrypted scan with a plan (`POST`), list, read the plan (`GET …/{id}`), map source servers to environments (`PUT …/{id}/mapping`), apply selected items (`POST …/{id}/apply`, 202 Job) and delete. See [IMPORT.md](IMPORT.md).

## Backups

Administrator routes under `/api/backups`: list snapshots, retention and backup schedules (`GET`), back up now (`POST`, 202 Job), save retention (`PUT /api/backups/settings`), download (`GET …/{name}/download`, `application/gzip`) and delete. Downloads and deletes are audited. See [BACKUPS.md](BACKUPS.md).

## Vulnerabilities

`GET /api/vulnerabilities` (everyone) returns open counts, the scanner and its advisory database, settings and SBOMs. `GET …/findings` filters findings by `state`, `severity`, `environment`, `artifact`, `fixable` and `q`, and `GET …/findings/{id}` adds evidence and history. `GET …/artifacts/{id}` and `…/artifacts/{id}/sbom?format=cyclonedx|spdx` read and download SBOMs. Administrators scan servers (`POST …/scan`, 202 Job), refresh the database (`POST …/refresh`), upload an offline copy (`POST …/database` with the `db.tar.gz` as the body), import SBOMs (`POST …/sboms`), dispute findings (`PUT …/findings/{id}/dispute`), delete SBOMs and save settings. The Procedure step is `vulnerability.scan` with environment targets. Governance:

- `GET`/`PUT …/policy` reads and saves criticality, remediation targets, feeds and gates.
- `POST …/intel/refresh` (202 Job) downloads KEV and EPSS; `POST …/intel?feed=kev|epss` uploads them.
- `PUT …/findings/{id}/workflow` sets the state, owner and due date (operators).
- `…/exceptions` lists, requests (operators), decides (`PUT …/{id}/decision`) and revokes exceptions.
- `GET …/gate` lists gate decisions.
- `GET …/findings/{id}/fixes` says whether updates fix a finding: its fix state, recheck date and every checked update with a verdict and evidence. `GET …/candidates` lists checked updates (`environment`, `artifact`); `POST …/candidates/check` (operators, 202 Job) checks a server, an SBOM or a finding for fixes. `GET …/findings?fix=` filters by fix state.
- `…/plans` generates (operators; `filter.findings` for chosen findings), reads, reviews and deletes remediation plans. `POST …/plans/{id}/dry-run` (operators, 202 Job) checks every step without changing anything; `POST …/plans/{id}/approval` (operators) opens its approval in Approvals when the policy says so. `GET …/rechecks` lists findings due for a fix check.
- `POST …/plans/{id}/runs` runs a reviewed plan (administrators): `when` is `now` (202 Job; 409 outside the maintenance windows unless `override` gives a reason) or `window` (201, scheduled). `procedures` maps step numbers to Procedures. `GET …/runs` (`?plan=`) and `…/runs/{id}` read runs with each step's backup, before and after states, rollback and verified findings; `DELETE …/runs/{id}` cancels a scheduled run.
- `GET …/reports/{kind}` downloads `summary`, `vulnerabilities`, `sboms`, `backups` (operators) or `remediation` as `format=json|csv|md`. `POST …/reports/{kind}/send` sends one to the Alerters (administrators), and `GET …/reports` lists what was sent.
- `…/drafts` lists (operators) and requests AI drafts (`kind` weekly, triage, update-risk or runbook with a `subject`; 202 Job); `PUT …/drafts/{id}/review` marks one reviewed or rejected (administrators).

Findings also filter by `priority`, `workflow`, `owner` (an ID, `me` or `none`) and `kev`, with the states `overdue`, `accepted` and `suppressed`. Exceptions take the kind `mitigate` with `mitigation` and `residualRisk`. Users limited to some servers under the policy's `access` see only what is linked to them. See [VULNERABILITIES.md](VULNERABILITIES.md).

The [software inventory](VULNERABILITIES.md#software-inventory) is under `/api/vulnerabilities/software`: `GET /api/vulnerabilities/software` lists packages across the fleet, grouped by name and version (`limit` up to 5,000, `offset`); `GET …/servers/{id}` and `GET …/stacks/{id}` list one Server's or Stack's packages; `GET …/servers/{id}/export` and `…/stacks/{id}/export` download them as `format=cyclonedx` (the default) or `spdx`, audited as `software.export`.

## Reviews

A review says what an action would do before it is done. It takes the same body as the action and runs the same checks, so what the action would refuse is refused here too. It only reads: nothing is created, started or sent.

| Review | Of |
| --- | --- |
| `POST /api/environments/{id}/containers/review`, `…/containers/{container}/replace/review` | Creating or replacing a container |
| `POST /api/environments/review`, `/api/kubeconfig/review`, `/api/kubernetes/cloud/review`, `/api/agents/install/review` | Connecting an environment, or making an install command |
| `POST /api/uptime/monitors/review` | Creating a monitor |
| `POST /api/backup-policies/review` | Saving a backup policy (`id` names the one being changed) |
| `POST /api/recovery/objectives/review` | Changing recovery objectives |
| `POST /api/compliance/assignments/review`, `…/scans/review`, `…/waivers/review`, `…/plans/review` | Assigning a benchmark, scanning, requesting a waiver, building a plan |
| `GET /api/compliance/waivers/{id}/review?action=approve` (or `reject`, `revoke`), `GET /api/compliance/plans/{id}/review?action=approval` (or `run`) | Deciding on a waiver; requesting approval of a plan or running it |

Each needs the same role or right as its action and answers with `action`, `target`, `changes` (at most 200; `total` counts them all and `hidden` those on resources you may not see), `prerequisites` (`state` is `met`, `unmet`, `warning` or `unknown`), `access` (credentials by name and scope, never their value), `notifies` (`reach` is `private`, `public` or `unknown`), `effects`, `runs`, `approval`, `evidence` (the last dry run) and `blocked`, which is true when a prerequisite is unmet.

## Backup policies

Administrator routes. `/api/backup-repositories` lists, creates, updates (current version; empty password and variable values keep the saved ones) and deletes restic repositories; secrets are never returned. `/api/backup-policies` lists, creates, reads (with the last 50 runs), updates and deletes policies. `POST /api/backup-policies/preview` asks the server which sources it can back up now, and `POST …/{id}/run` queues a `backup.run` execution (202 Job). `/api/backup-servers` rolls each Server's policies up into its backup status, last and next backups and recovery points, `GET /api/backup-servers/{id}` adds its newest recovery points, and `POST /api/backup-servers/{id}/run` queues a run of each of its enabled policies (202, the jobs queued and the policies already running). Procedures use the `backup.run` step with backup-policy targets, and `backup.verify` with backup-repository targets, and `backup.restoretest` with backup-policy targets. See [BACKUP-POLICIES.md](BACKUP-POLICIES.md).

## Alerts

`GET /api/alerts` (everyone; `state=open|all`, `limit`) lists alerts with their deliveries. `GET /api/alerts/triage` filters, groups, counts and pages them for the Alerts page ([Triage](ALERTS.md#triage)). Notification events group the same way with `GET /api/notify/event-groups`. Operators resolve them with `POST /api/alerts/{id}/resolve`. Administrators manage Alerters under `/api/alerters`: list, create, update (current version; empty secret fields keep saved values), delete, and `POST …/{id}/test`, which sends at once (502 with the destination's error). See [ALERTS.md](ALERTS.md).

## Logs, inspection and commands

Container logs (`GET …/containers/{container}/logs`) and Compose service logs (`GET /api/stacks/{id}/logs`) take `tail`, `since`, `until`, `stream`, `timestamps`, `q`, `regex`, `ignoreCase` and `invert` (plus `service` for stacks), and return `{logs, lines, matched, limited}`. Inspections mask environment values; `?reveal=true` is for administrators. The roles that may read logs and inspections are set in Settings → People & Access → Container Access and enforced for API keys too. `POST …/containers/{container}/exec` runs a command as a 202 Job. Container input takes `args` (additional docker run options) and `build` (a saved build's ID). See [LOGS.md](LOGS.md) and [CONTAINERS.md](CONTAINERS.md).

## Docker volumes

`/api/environments/{id}/volumes`: list (`?sizes=true` measures disk usage) and inspect (everyone); create, remove, prune (`{"all": true}` for named volumes) and `POST …/{volume}/attach`, which queues a container replacement (administrators). 409 for duplicates, volumes in use and taken mount paths. See [VOLUMES.md](VOLUMES.md).

## Docker networks

`/api/environments/{id}/networks`: list and inspect (everyone); create, remove, prune, and `POST …/{network}/connect` or `…/disconnect` (administrators). Engine errors keep their status (404 for unknown containers, 409 for duplicates and networks in use). See [NETWORKS.md](NETWORKS.md).

## Image builds

Administrator routes under `/api/builds`: list (secret values are never returned), create, update (current version), delete, and `POST /api/builds/{id}/run` (202 Job, 409 while running). Webhook triggers accept the `build.run` action. See [BUILDS.md](BUILDS.md).

## Checkouts

Administrator routes under `/api/checkouts`: list, create, update (current version), delete, and `POST /api/checkouts/{id}/{action}` with `pull`, `run` (optional `command`) or `remove`, which return 202 Job. See [CHECKOUTS.md](CHECKOUTS.md).

## Git integration

Administrator routes under `/api/git`: GET/POST accounts and repositories; PUT/DELETE each by ID; GET repository snapshot; POST repository sync, deploy and webhook-secret. Sync/deploy return 202 Job. Repository updates require the current version. Credentials and webhook secrets are never listed; newly generated webhook secrets are returned once. See [GIT.md](GIT.md) for input fields and limits.

`POST /hooks/git/{id}` is a separate provider-authenticated route, outside browser session/CSRF protection. It validates provider signatures/tokens, branch and owner, then transactionally deduplicates and enqueues a job. Normal `/api` protection is unchanged.

## Multi-server management

Browser routes use existing sessions and mutation protection. All users can list servers; other routes require admin.

| Method | Route | Purpose |
| --- | --- | --- |
| GET | `/api/agents` | Server names/tags, lastSeen, online/revoked, certificateExpires |
| PUT | `/api/agents/{id}` | Update name and tags |
| POST | `/api/agents/{id}/revoke` | Permanently revoke server identity and active requests |
| GET | `/api/agent-keys` | Key metadata, usage counts, expiry and revocation; never secrets |
| POST | `/api/agent-keys` | Create `{name,tags,days,maxUses}`; return `{id,key}` once (201) |
| DELETE | `/api/agent-keys/{id}` | Revoke onboarding key; preserve enrolled hosts |

Deleting the corresponding environment removes the server identity after existing stack/Git references are removed. Key `days` is 1–365; `maxUses=0` means unlimited. Names are 1–80 characters; at most 20 tags, each up to 40 characters.

Agent-only POST routes under `/agent/v1/`: `enroll` accepts `{Key,Name,CSR}` (base64 DER Ed25519 CSR) and returns `{ID,Certificate}`; `poll` returns a task or 204 after 20 seconds; `result` accepts sequenced bounded output; `lease` checks whether a task is still active (410 if gone); `renew` accepts a fresh CSR. Except enrolment, requests require `X-WMI-Certificate`, `X-WMI-Time`, `X-WMI-Nonce` and `X-WMI-Signature` from `internal/agentprotocol`. The protocol is internal and versioned as v1, not a general-purpose Docker proxy or public automation API. See [Agent setup](AGENT-SETUP.md) for TLS, replay and recovery behavior.

## Resource syncs

Administrator routes under `/api/gitops`: GET/POST `syncs`; PUT/DELETE `syncs/{id}` (edits require the current `version` and discard the plan); POST `syncs/{id}/refresh` queues a plan (202 Job); GET `syncs/{id}/plan` returns the saved plan and its `digest`; POST `syncs/{id}/apply` with `{digest}` queues the reviewed plan (202 Job, or 409 if that is not the current plan); GET `export` returns `{toml}`. Apply re-fetches the reviewed commits and fails without changes if the recomputed plan differs. `GET /schemas/resource-sync.json` serves the TOML JSON Schema without a session. See [GITOPS.md](GITOPS.md).

## Git webhook triggers and Resource Sync

The management catalog includes `/api/webhooks` and `/api/gitops` for administrators, including WebSocket requests. Webhook secrets are returned once on rotation; delivery history uses `before`/`nextCursor` pagination. Provider callbacks use `/hooks/automation/{id}` with provider authentication instead of session/API-key authentication. See [Git webhooks](WEBHOOKS.md).

## Other modules

These modules have their own documentation; their routes, roles and fields are in [openapi.json](openapi.json):

| Prefix | Module |
|---|---|
| `/api/incidents`, `/api/oncall`, `/api/escalation-policies`, `/api/incident-rules`, `/api/incident-integrations`, `/api/incident-providers`, `/api/incident-assets`, `/api/me/contact-methods` | [Incidents and on-call](INCIDENTS.md) |
| `/api/observe`; Prometheus- and Loki-compatible reads under `/api/prom/api/v1` and `/api/loki/loki/api/v1` | [Observe](OBSERVABILITY.md): queries, Explore history, alert rules, silences, SLOs, data sources, ingestion, telemetry storage, correlations, snapshots and Grafana migration |
| `/api/dashboards`, `/api/dashboard-folders`, `/api/dashboard-library-panels`, `/api/dashboard-import` | [Dashboards](DASHBOARDS.md) |
| `/api/infrastructure/overview`, `/api/monitoring` | [Infrastructure Overview and Monitoring](MONITORING.md) |
| `/api/inventory` | [Inventory, Service Map and Hardware](INVENTORY.md) |
| `/api/compliance` | [Compliance and drift](COMPLIANCE.md) |
| `/api/search`, `/api/attention` | [Search everything](SEARCH.md) and what needs attention |
| `/api/iam` | [Groups, permissions and service accounts](PERMISSIONS.md) |
| `/api/iam/connected-apps`, `/api/me/connected-apps`; tokens under `/oauth/apps` | [Connected apps](CONNECTED-APPS.md) |
| `/api/authentication`, `/api/auth` | [Authentication](AUTHENTICATION.md) |
| `/api/addons` | [Core add-ons](ADDONS.md) |
| `/api/plugins`, `/api/marketplace` | [Plugins](PLUGINS.md) |
| `/api/fleets`, `/api/proxmox`, `/api/aci`, `/api/kubernetes` | [Fleets](FLEETS.md), [Proxmox](PROXMOX.md), [Azure containers](AZURE-CONTAINERS.md), [Kubernetes](KUBERNETES.md) |
| `/api/start` | [Start page](START-PAGE.md) |
| `/api/app-catalog` | [App catalog](APP-CATALOG.md) |
| `/api/websites`, `/api/templates` | [Websites](WEBSITES.md), [App templates](TEMPLATES.md) |
| `/api/backup-repositories`, `/api/backup-snapshots`, `/api/backup-recovery`, `/api/backup-restores` and other `/api/backup-*` | [Backup administration](BACKUP-ADMINISTRATION.md) |
| `/api/mcp` | [MCP server](MCP.md) |
| `/api/fail2ban` | [Fail2ban](FAIL2BAN.md): jails, banned addresses, ban and unban requests, settings |
| `/api/crowdsec`, `/api/intrusion` | [CrowdSec](CROWDSEC.md): decisions, alerts, connections, ban and unban requests, settings; Intrusion Protection and the Never Ban list |
| `/api/costs` | [Cost](COST.md) |
| `/api/cloud` | [Cloud](CLOUD.md): provider connections, catalogs, cloud servers and settings |
| `/api/changes` | [Change Calendar](CHANGE-CALENDAR.md): freeze windows, overrides, change requests and the ledger; [Recent Changes](CHANGE-TIMELINE.md): what changed, and what changed before a problem |
| `/api/runbooks` | [Runbooks](RUNBOOKS.md) |
| `/api/chatops` | [ChatOps](CHATOPS.md): connections, linked chat accounts, waiting requests and activity |
| `/api/notify` | [Notifications](NOTIFICATIONS.md): event types and events |
| `/api/teleport` | [Teleport](TELEPORT.md) |
| `/api/secret-backends` | [External secret backends](AUTOMATION-RESOURCES.md), including OpenBao for `bao://` references |

## Health probes

Three unauthenticated endpoints report Core's health:

| Path | Answers 200 when | Use it for |
|---|---|---|
| `/livez` | The process serves HTTP (`{"status":"alive","version":…}`) | Liveness: restart Core only when this fails |
| `/readyz` | The database answers within 2 seconds, the jobs dispatcher looked for work recently (within three poll intervals, at least 15 seconds), and schedules were polled within a minute | Readiness and startup: send traffic only when this passes |
| `/healthz` | The database answers (`{"status":"ok"}`, no version) | Earlier deployments; prefer `/readyz` |

`/readyz` answers 503 with `"status":"not ready"` while Core starts or when something is wrong, and lists each check with `ok`, a `detail` (such as how long ago the dispatcher looked for work) and, when it fails, an `action`:

```json
{"status":"not ready","version":"1.4.0","checks":{
  "database":{"ok":true,"detail":"answered in 2ms"},
  "jobs":{"ok":true,"detail":"looked for work 640ms ago"},
  "schedules":{"ok":false,"detail":"schedules have not been polled yet","action":"Wait a few seconds after Core starts; if it persists, check Core's log for schedule polling errors"}}}
```

While Core updates its database before it starts ([Database updates](UPGRADES.md#database-updates-before-core-starts)), `/readyz` answers **200** with `"status":"migrating"`, so Docker and Kubernetes keep Core in service and visitors reach the progress page; it answers 503 `"not ready"` only if the update fails, and Core exits a minute later so its restart policy tries again. `/livez` answers as usual and `/healthz` answers `{"status":"maintenance"}`. Every other API answers 503 with `X-WMI-Maintenance: 1` and `Retry-After: 5` until Core starts, except `GET /api/maintenance`.

`GET /api/maintenance` is public and names no table, index or value. During an update it answers `active: true`, `reason` (`pgvector` for the move to the pgvector image, `collation` for a text index rebuild only), `version`, `outcome` (`running`, `done`, `kept` when the move failed and the previous database was kept, or `failed`), `message`, `startedAt`, `finishedAt` and `steps`: each with `key`, `label`, `status` (`waiting`, `running`, `done`, `skipped` or `failed`), `detail` and, while it runs, `progress` (`done`, `total`, `bytesDone`, `bytesTotal`, `etaSeconds`). A running Core answers `{"active":false}`. The web app uses it to show **Updating the Database**. It is not in [openapi.json](openapi.json), like the probes.

The Docker image's `HEALTHCHECK` uses `/readyz`. In Kubernetes:

```yaml
livenessProbe:
  httpGet: { path: /livez, port: 8080 }
  periodSeconds: 10
  failureThreshold: 6
readinessProbe:
  httpGet: { path: /readyz, port: 8080 }
  periodSeconds: 10
startupProbe:
  httpGet: { path: /readyz, port: 8080 }
  periodSeconds: 5
  failureThreshold: 60
```

A database outage makes Core not ready rather than dead, so it is not restarted for something a restart cannot fix.
