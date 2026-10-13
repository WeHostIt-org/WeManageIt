# Pangolin

[Pangolin](https://docs.pangolin.net) owns routing, tunnels and network access: its sites (Newt connectors) reach your servers, and its public and private resources decide who reaches which workload. WeManageIt connects to an organization through Pangolin's [Integration API](https://docs.pangolin.net/manage/integration-api) to link that routing to the containers, Compose services and servers it manages. Pangolin stays authoritative for routing and access; WeManageIt's inventory stays authoritative for workloads.

## Connections

**Integrations → Pangolin → Add connection** (administrators):

- **Integration API address**: `https://api.your-domain.com/v1` for a self-hosted installation with the Integration API [enabled](https://docs.pangolin.net/self-host/advanced/integration-api), or `https://api.pangolin.net/v1` for Pangolin Cloud. `/v1` is added when missing. Only HTTPS is accepted.
- **Organization ID**: as it appears in Pangolin's addresses, such as `acme`.
- **API key**: create one under the organization's **API Keys** with only the permissions you use. Reading sites, resources, targets and domains is enough to start; later features say which permissions they need. Enter the key, or name a secret **shared value** that holds it, so it rotates with your other secrets. Keys are saved encrypted, never returned by the API, and kept out of error messages, execution logs and the audit log, even when an answer from Pangolin repeats them.
- **Key scope**: an organization key is limited to its organization and is the default. A root key (self-hosted only, from Server Admin → API Keys) reaches every organization. Choosing one is a separate, explicit decision: it requires **allow server-wide operations**, and server-wide operations require a root key.
- **CA certificate**: PEM, for an installation behind a private CA. Leaving it empty when editing keeps the pinned CA; **Remove the pinned CA** returns to public certificates.
- **Dashboard address**: optional, for **Open in Pangolin** links.

**Test connection** only reads. It reads the organization, then its sites and domains. Each check is **ok**, **denied** (the key lacks that permission) or **failed**, and the result is kept with the connection. If a key described as an organization key can list every organization, the test warns that it is broader than it needs to be.

Removing a connection forgets it in WeManageIt; nothing changes in Pangolin. Connections are not part of Resource Sync or other exports.

API: `GET/POST /api/pangolin/connections`, `PUT/DELETE /api/pangolin/connections/{id}`, `POST /api/pangolin/connections/{id}/test`. See [openapi.json](openapi.json).

## API versions, capabilities and partial changes

Pangolin serves one Integration API version, `v1`; releases differ in which routes they have. WeManageIt checks routes instead of assuming a release. Current releases name public resources `/public-resource` and keep `/resource` as an alias; older ones have only `/resource`. Requests use whichever family the connection has, along with that family's request fields (`mode`, or the older `http` and `protocol`). A server with neither is refused as an unsupported Integration API.

**Capabilities** (shown after a successful test, or on request) probe what the key may do, using reads only:

| State | Meaning |
| --- | --- |
| available | The key may do it |
| denied | The key lacks the permission; edit it under API Keys |
| unsupported | This Pangolin release has no such route |
| edition | Not licensed in this edition |
| unchecked | Only a change would tell, so it is checked when first used |

The **edition** is inferred from what the server serves, never assumed: Pangolin Cloud by its address (`api.pangolin.net`), Enterprise when the licensed action audit log is available, Community when it answers that a license is needed, and Unknown otherwise (for example, when the key may not read the audit log). Features that need a capability explain why they are unavailable and what to change.

**Retries**: reads (and deletions) that cannot connect or get 429, 502, 503 or 504 are tried up to three times with doubling waits. Creating or changing objects is never retried blindly. Instead, changes of several steps are recorded as **operations**: each created object is recorded as soon as it exists. A failed operation, or one interrupted by a Core restart, can be **undone**, which removes what it created, newest first. Objects already gone count as removed. Operations are listed under the connection with their steps.

## Inventory

**Import** reads every page of the organization's sites, public resources and their targets, private resources and domains. WeManageIt keeps them under Pangolin's stable IDs. Imports also run every 15 minutes. An import older than 30 minutes is shown as **stale**. A failed import keeps the previous one and shows why.

Mapping never guesses ownership. A site is **linked** by an administrator to the server its connector reaches. Each target through a linked site is then matched against that server's containers only:

| Target | Matches |
| --- | --- |
| A container's name | That container |
| A Compose service's name | The service (project/service), covering its replicas |
| A container's address on a Docker network | That container |
| `localhost`, `127.0.0.1`, `host.docker.internal` or the Docker bridge gateway, and a port | The container publishing that host port |

Stopped containers never match. When one workload fits, the target is **matched**. When several fit, it is **ambiguous**, with the candidates listed. When none fits, or the site is not linked, it is **unmapped**, with the reason. An administrator can settle any target by **linking** it to a container, a Compose service or the host. Private resources map the same way. Network (CIDR) resources map to the network they reach through the site, and host addresses to the server itself.

Each public resource shows its address (domain, or raw TCP/UDP proxy port) and what Pangolin asks of visitors: Pangolin sign-in, password, PIN code, email allow list or header authentication. Raw TCP and UDP resources have no Pangolin authentication.

## Sites and connectors

A site is how Pangolin reaches a server: a connector (Newt) running there. Under **Inventory**, each site shows its connector:

- **Create site** (needs the key's create-site permission and the connection's dashboard address, which connectors connect to): Pangolin creates the site with fresh credentials. The secret is saved as the secret shared value `PANGOLIN_SITE_<id>_NEWT_SECRET`. The connector is deployed on the chosen server as `pangolin-newt-<site>` with `PANGOLIN_ENDPOINT`, `NEWT_ID` and the secret bound from that value, restarting unless stopped, optionally on a Docker network. Its image defaults to a pinned Newt release (`fosrl/newt:1.17.0`). The site is linked to the server, and WeManageIt waits up to two minutes for Pangolin to see it online. **Nothing is published through a new site.** If the connector cannot be deployed, the site creation is an operation that can be undone.
- **Adopt connector**: records a Newt container already running on the linked server as the site's connector, as it is. WeManageIt does not change, rotate or update an adopted connector, and publishes nothing.
- **Rotate credentials**: Pangolin's Integration API cannot regenerate a site's credentials, so regenerate them on the site's Credentials page in Pangolin and enter the new secret (and Newt ID, if it changed). The secret replaces the shared value, and the connector is redeployed with it.
- **Update**: redeploys the connector with another image, given by version tag or digest.

Redeployments replace the connector the way container edits do. The previous container is stopped and kept as a backup until the new one runs, and restored if it does not. Once Pangolin sees the site online again, the backup is removed, since a connector keeps no data and the backup would still hold the old credentials. Each connector shows its state (deploying, running, connecting, failed or adopted), image, whether its container runs and whether Pangolin sees the site online.

## Networking & access on workloads

Every container row on **Containers** has **Networking & access**. It lists each Pangolin resource that reaches the container, directly or through its Compose service, on servers a site is linked to:

- **Public** resources: the domain or raw TCP/UDP proxy port; what Pangolin asks of visitors, **Open to anyone** when nothing, or **No Pangolin authentication** for raw TCP and UDP; whether the resource is disabled or blocked.
- **Private** resources: reachable by Pangolin clients given access.
- The target and the site it goes through, whether the site is online, the target's health check state, how the mapping was made, and **Open in Pangolin** when the connection has a dashboard address.

The container stays WeManageIt's inventory record; this is Pangolin's evidence about it, with each connection's import time. Stale or failed imports, and ambiguous targets that may reach the container, are flagged: an empty list is never proof that the workload is unreachable. Anyone who may read the server's containers may read this.

## Publishing workloads

Administrators publish a container, or its whole Compose service, from **Containers → Networking & access → Publish through Pangolin**:

- **Site**: one linked to this server, so traffic reaches the right place.
- **HTTP on a domain** (a verified domain and optional subdomain; the site reaches the target over http or https), or a **raw TCP or UDP port** on Pangolin's proxy. Raw ports have no Pangolin authentication, and the plan warns about that.
- **Access** for HTTP: require Pangolin sign-in, optionally limited to roles (the organization's admin role cannot be assigned).
- **Target address**: by default the container or service name, which the site's connector resolves when it shares a Docker network with the workload.

**Review plan** first imports Pangolin's current state, then lists the steps (create or update the resource and target, set access), checks and conflicts:

- **Workload**: it is running.
- **Port**: the image declares it or it is published. Otherwise it is *unverified*, and Pangolin's health check will tell.
- **Reachability**: the site's connector container (`fosrl/newt`) shares a Docker network with the workload. If it shares none, that is a conflict. A chosen address, or a connector that does not run in Docker on the server, is *unverified*.
- **Conflicts** block the plan: the domain or proxy port is used by a resource WeManageIt does not manage for this workload, the site is not linked to this server, the domain is unverified, the workload is stopped or missing, or another configuration owner manages the resource.

**Apply plan** runs a `pangolin.publish` execution. It plans again and stops without changing anything if the result differs from what was reviewed. Each created object is recorded as an operation step and **managed** for the workload. If a step fails, for example because the key may not create targets, the execution says which objects exist, and the operation can be undone. Applying the same plan again changes nothing. Changing access, the port or the target updates the managed objects in place.

**Unpublish** (on a managed exposure) runs `pangolin.unpublish`. It deletes the targets, then the resources WeManageIt created. Objects it adopted are released, not deleted, and objects another owner manages are refused. Nothing else in Pangolin is touched.

## Blueprints, labels and configuration owners

Pangolin can be configured from [blueprints](https://docs.pangolin.net/manage/blueprints): YAML keyed by each resource's identifier (its `niceId`). WeManageIt treats every managed object as having exactly one **configuration owner**, so two reconcilers never undo each other:

| Owner | How it configures Pangolin |
| --- | --- |
| WeManageIt publishing | Containers → Networking & access → Publish |
| A blueprint in a [resource sync](GITOPS.md) | `[[pangolin_blueprint]]`, applied through the Integration API |
| Compose labels | `pangolin.public-resources.<key>.…` labels, which the site's connector reads from the Docker socket |

**Resource syncs** declare blueprints next to repositories, deployments and stacks:

```toml
[[pangolin_blueprint]]
name = "shop"
connection = "Edge"          # a connection under Integrations → Pangolin
file = "pangolin/shop.yaml"  # in the sync's repository; or blueprint = """…""" inline
after = ["stack:shop"]
```

Refreshing the sync imports Pangolin's current state and plans:

- **create**: the first apply. Notes list resources Pangolin will create.
- **update**: the blueprint changed, or Pangolin **drifted** from Git (name, mode, domain, proxy port, sign-in, targets, private destinations). Applying restores Git.
- **unchanged**.

A plan fails when the blueprint declares a resource another owner manages, naming that owner, so the change is made where the resource is configured. Applying uses `PUT /org/{org}/blueprint` (the key needs the blueprint permission; capabilities include it) and records the declared resources as owned by `blueprint:<sync>/<name>`. Pangolin creates and updates by identifier and does not delete resources a blueprint stops declaring; remove those in Pangolin. When a declaration leaves Git, the sync **retains** it, and with pruning **releases** it: the resources stop being owned by the blueprint and stay in Pangolin.

**Compose labels** on linked servers are detected at each import. Resources they declare are owned by those labels (shown as *Compose labels (server/project)*), since the connector applies them continuously. When labels claim an object another owner manages, the inventory lists the conflict.

**Publishing** refuses resources owned by a blueprint or labels, and a domain already used by one, with a message saying where to change it. Unpublishing never deletes them. The inventory shows each resource's owner.

## Changes: target switches and access

**Changes** (under the connection's inventory) are reviewed Pangolin operations that Procedures can run as **Run an approved Pangolin change** steps (`pangolin.change`), or that run by hand:

- **Switch targets**: add a target (always with a Pangolin health check, on a path you choose) and/or enable existing targets. WeManageIt waits until **every** new target reports *healthy*, then disables the old ones. A target with *unknown* health has not proven anything, so it is not treated as ready. If the new targets do not become healthy within the readiness wait (default 120 seconds), the added targets are removed, the others return to their previous state, and the run fails without switching traffic.
- **Change access**: require or drop Pangolin sign-in, set roles, or block access. The result is read back to verify it.

Every change needs **another administrator's approval**. The author cannot approve it, and editing resets the approval. A change can be limited to **maintenance windows**: outside them a run does nothing and reports the next window. Each run records the resource's state before it (sign-in, blocking, roles, and which targets were enabled), and **Roll back** restores it. For a **stateful** workload, a healthy probe does not show its data is consistent for failover, so such changes must acknowledge that the data is replicated or restored, and each run repeats the warning.

## Containing vulnerable workloads

When a vulnerability cannot be fixed yet, a [network-access mitigation](VULNERABILITIES.md) can contain the Pangolin resource that reaches the workload: **block all access**, or **require Pangolin sign-in**, optionally only for chosen roles. The mitigation records its scope, expiry and residual risk, and needs another administrator's approval like any exception.

- **Approval applies it.** WeManageIt reads the resource's sign-in, blocking and roles, applies the restriction and reads it back before the mitigation is approved. If Pangolin refuses, the mitigation stays pending.
- **Nothing in WeManageIt undoes it.** While a resource is contained, publishing, unpublishing, blueprint applies (including drift correction) and Pangolin changes refuse it, saying which mitigation contains it and until when. The inventory marks it.
- **It ends with the mitigation.** Revoked, rejected or expired mitigations restore the recorded policy. With *restore when fixed*, the policy returns once rescans resolve the mitigation's findings, after the exact running artifacts are scanned again. Until then the findings are *mitigated, not fixed*.
- **Compose labels** can't be contained, because Pangolin's connector reapplies them; restrict those in the labels.

## Recovering applications to another server

A **recovery** brings an application back on another server from its backup, then moves its Pangolin resource there. It starts from a [reviewed restore plan](BACKUP-POLICIES.md) (Backups → restore to a directory or to another server), so the data restored is exactly what was reviewed. It runs by hand or as a Procedure's **Recover an application and move its Pangolin route** step (`pangolin.recovery`):

1. **Restore**: the reviewed plan runs once on the recovery server. A failed restore stops there with Pangolin untouched.
2. **Readiness**: every container of the restored workload (a container, or a Compose service's containers) must run and report *healthy* through its Docker health check within the readiness wait (default 5 minutes). A workload without a health check cannot show readiness, so a recovery never switches to it.
3. **Switch** (not for drills): after another administrator's approval, WeManageIt records the resource's targets and access, adds a health-checked target through a site linked to the recovery server, waits until Pangolin reports it healthy, then disables the old targets. If the new target never becomes healthy, the old targets are restored. The resource keeps its domain, sign-in, blocking and roles, which are verified after the switch.
4. **Record**: the backup snapshot, the old and new targets, and how long it took. **Roll back** returns traffic to the old targets once.

A **drill** does steps 1 and 2 only, to prove the backup brings the application back. Drills must stay isolated: a drill refuses to run, before restoring anything, if any Pangolin target already reaches its workload, and checks again afterwards. They never add targets.

## Protecting a self-hosted Pangolin

**Protect this Pangolin** (or `POST /api/pangolin/protection/plan`) writes a backup recipe for the installation itself. Point it at the server it runs on and the host directory mounted at `/app/config`, which holds `config.yml`, the SQLite database, keys and Traefik's certificates. It finds the Pangolin, Gerbil, Traefik and connector containers and their images, then proposes a [backup policy](BACKUP-POLICIES.md) to review and save:

- **Config directory** (and any extra paths) as a path source.
- **A consistent database**: for SQLite, `docker pause` before and `docker unpause` after the backup, so the database and its write-ahead log are copied while Pangolin cannot write. Tunnels keep running, and post hooks run even when a backup fails. For PostgreSQL, a `pg_dump` command source.
- **Versions**: a `docker inspect` command source that saves the exact images in `pangolin-versions.txt` in every backup. Pinned versions matter, so the recipe warns about moving tags such as `latest`.
- How the Docker CLI runs can be changed (`sudo docker`, `podman`).

With the [backup gate](BACKUP-POLICIES.md) on, image updates of the Pangolin containers wait until the config directory has a recent backup with a passed restore test.

**Restoring**: on the replacement server, restore the config directory (and the database dump), start the **same image versions** listed in `pangolin-versions.txt`, check sign-in and sites, then upgrade. Pangolin migrates its database forward when it starts, never back. Keep a way to reach WeManageIt that does not go through this Pangolin, such as a LAN address, VPN or SSH tunnel, since you will need WeManageIt while Pangolin is down. The recipe warns when WeManageIt's public address is a resource of this Pangolin. Agents connect to Core outbound and keep working.

**Export evidence** downloads what the Integration API shows. It is configuration evidence, not a backup: it has no database, keys, certificates, users or secrets.

## Health, events and audit

**Health** is followed at every import (every 15 minutes, and on demand). When a site goes offline or an enabled target's health check turns unhealthy, WeManageIt records a health event and raises a **Pangolin sites and targets** alert through your [Alerters](ALERTS.md), resolving it when the site or target recovers. A target with *unknown* health has shown nothing, so it neither raises nor resolves an alert. There is no separate notification system.

**Events** are Pangolin's access, request, connection and administrative (action) logs, kept beside WeManageIt's own history:

- **Streaming** (where your edition has Pangolin's event streaming): **Stream events here** creates an HTTP destination in Pangolin that sends action, access and connection logs to `/hooks/pangolin/<connection>/events`. Requests carry a bearer token WeManageIt keeps only as a hash. Pangolin's JSON array, NDJSON and single-event formats are accepted, and replayed events are recognized as duplicates.
- **Polling** (where the key may read the action log): each import reads the log since the last one. Pangolin returns it newest first, so when one poll cannot read everything, the older unread events stay **pending** and the next polls read back through them before the cursor moves on. Nothing is skipped, and the page says it is *catching up*.
- Administrative actions are also written to WeManageIt's **audit log**, attributed to `pangolin:<actor>` with the outcome *external*.
- Credential-like fields (passwords, tokens, keys, cookies, PIN codes) are redacted before anything is kept. Events are kept 90 days by default (1–3650), then pruned.
- Without a recent stream or poll, events are marked **stale**. On an edition without the action log or streaming, the page says so, and health is still followed. Streaming starts from when it is set up; it does not backfill history.

## Vulnerability priorities

Pangolin's evidence feeds [vulnerability priorities](VULNERABILITIES.md#prioritization) for the exact images behind each route. Containers public with no authentication (raw TCP and UDP always) count most, public behind authentication next, private access least. Stale evidence still counts. A server whose Pangolin evidence is stale, failed or ambiguous is marked unknown for workloads without a known route. Missing evidence never makes a workload look isolated. Disabled or blocked resources and disabled targets do not count. Priorities follow each import and link change.

## Identity and role alignment

**Identity & access → Pangolin roles** aligns WeManageIt people and roles with a Pangolin organization's members and roles. Pangolin decides who can **reach** a resource on the network; WeManageIt decides what someone may **do** in WeManageIt. The two are aligned, never merged: a Pangolin login, a Pangolin role (even one named like an administrator role) or a forwarded header never grants WeManageIt administration.

**Who corresponds to whom.** People correspond only through stable identifiers:

- **Same provider:** when Pangolin and WeManageIt sign people in with the same identity provider, link the Pangolin identity provider (by its ID) to the WeManageIt provider, confirming that both use the same issuer and that Pangolin takes usernames from the subject (`sub`) claim. Pangolin OIDC users from it then correspond to the WeManageIt identity with that subject. Pairwise subjects can differ between clients; when they do, do not link the providers.
- **Approved links:** link a Pangolin user to a WeManageIt account by hand, after confirming who they are.

Emails and names are never matched. A Pangolin user matched to two accounts, or the reverse, is a collision and changes nothing until you approve one link.

**Role bindings** pair a Pangolin role with an identity-provider group. Each binding chooses who owns the grant:

- **Report drift only** (aligned): shows where Pangolin role membership and group membership differ, and changes nothing.
- **Pangolin decides** (import): holding the Pangolin role grants a WeManageIt viewer or operator role, read through the API on the server side; never administrator. The grant is removed when the membership ends, and only if this binding granted it.
- **WeManageIt assigns** (managed): members of the group get the Pangolin role. WeManageIt removes only the role assignments it made; assignments made in Pangolin are reported, not touched. Assigning a Pangolin administrator role needs explicit confirmation.

A role is never both imported and managed, since each direction would recreate what the other revoked. The role must exist in the organization; if it is renamed or deleted, its bindings stop until reviewed.

**Review changes** reads both sides and lists, without changing anything: the changes, what cannot apply and why, the differences left as they are, who corresponds to whom (and who does not, with a **Link** action), and what each role **reaches**, from the last inventory sync. Raw TCP/UDP resources are listed apart: Pangolin cannot put them behind sign-in, so roles do not limit who reaches them.

**Apply** queues a `pangolin.roles` job that applies exactly the reviewed plan, and fails if anything changed since. Each change is tried up to three times while Pangolin answers that a retry may help; one failure does not stop the others, and the run is marked partial. Each run keeps per-person evidence: roles before and after, attempts and errors.

**Revocation.** When a WeManageIt account is suspended, disabled, offboarded or deleted, or leaves the group, the next plan removes the Pangolin roles WeManageIt assigned. If that was their only role in the organization, the plan removes them **from this organization**; their Pangolin account and other organizations stay. Evidence records how long Pangolin access outlived the WeManageIt change. Pangolin sessions already open are not ended through the Integration API; they last until Pangolin's own session expiry. Pangolin's own IdP role mappings are applied by Pangolin at sign-in, not continuously.

**Editions.** Some Pangolin releases give each person one role. WeManageIt learns which at the first assignment and never replaces someone's role silently: a change that would is blocked with an explanation, so use a role that includes both, or assign it in Pangolin.

**Containment.** While an emergency containment is active on the connection, role additions wait, so a sign-in or reconcile cannot undo it.

Every link, binding, plan applied and run is audited. All of it needs an administrator, and changes need a step-up.

## Running WeManageIt behind Pangolin

Pangolin can publish WeManageIt itself as an HTTP resource. Pangolin decides who reaches it; WeManageIt still signs people in and checks its own roles.

- **Address**: set **Settings → Authentication → public origin** to the Pangolin address, such as `https://manage.example.com`. OIDC callbacks (`/auth/callback/<provider>`), approval links and the address Actions call are built from it, never from `Host` or `X-Forwarded-Host`.
- **Sign-in**: Pangolin sign-in in front of WeManageIt is an extra gate, not a WeManageIt login. A shared OIDC provider (where your Pangolin edition supports one) can sign people in to both, but each keeps its own authorization. WeManageIt **never** reads identity or roles from proxy headers (`Remote-User`, `Remote-Email`, `Remote-Role`, `X-Forwarded-User`, `X-Auth-Request-User`): a request carrying them is anonymous unless it has a WeManageIt session or API key, and a viewer stays a viewer. Mapping roles between the two is tracked separately (WMI-1163–1167).
- **WebSockets**: terminals, job and execution streams and the API socket (`/api/ws`) work through Pangolin's proxy with the browser's WeManageIt session.
- **API and CLI**: API clients keep using `Authorization: Bearer <WeManageIt API key>`. To pass a Pangolin resource that requires sign-in, create a resource **access token** in Pangolin (or through `POST /public-resource/{id}/access-token`) and give `wmi` it as `WMI_PANGOLIN_TOKEN=<id>.<token>`. It is sent as Pangolin's `P-Access-Token-Id` and `P-Access-Token` headers on every request, including terminal WebSockets. Pangolin's header authentication uses HTTP Basic `Authorization`, which would replace the API key, so use access tokens for API clients instead.
- **Agents** connect to Core outbound with their own certificates and enrollment, as before; give them a route that does not require Pangolin sign-in (a separate resource, or a direct address).

## Verification

Tests run against `internal/modules/pangolin/pangolintest`, a stand-in for the Integration API built from Pangolin 1.24.0's published OpenAPI document and route handlers. It serves the same paths and `{data, success, error, message, status}` answers, organization and root keys, per-key permissions, older `/resource`-only releases, unlicensed features, blueprints and target health checks.

**Contract.** The stand-in enforces Pangolin 1.24.0's published OpenAPI document (`pangolintest/openapi-1.24.0.json`, pruned to the routes WeManageIt uses) on every request, as Pangolin's validation does. The route and method must exist, query parameters must be declared, and bodies must match their schemas: required fields, unknown fields, types, enums, bounds and patterns, through `anyOf` and `allOf`. Violations answer 400, and every Pangolin test fails if any request broke the contract, even where WeManageIt tolerated the error. This caught that target updates must send the whole target, that resource updates take no mode, and that roles page by `pageSize`.

| Test | Covers |
| --- | --- |
| `TestPangolinConnections` | Connections, keys, CAs, read-only tests, redaction |
| `TestPangolinAdapter` | Route families, capabilities, editions, retries, operation undo |
| `TestPangolinInventory`, `TestPangolinWorkloadAccess` | Imports, mapping and workload access, with containers listed through a real enrolled agent |
| `TestPangolinVulnerabilityExposure` | Ingress in priorities for scanned findings |
| `TestPangolinPublish` | Plans, conflicts, idempotent applies, partial failures, unpublishing |
| `TestPangolinSites`, `TestReplaceNow` | Site provisioning, adoption, rotation and updates; connector replacement through a real agent |
| `TestPangolinBlueprints` (`internal/modules/gitops`) | Blueprints in resource syncs, drift, ownership |
| `TestPangolinChanges` | Target switches and access changes, approvals, windows, rollback, Procedures |
| `TestPangolinRecovery` | Drills and recoveries from a real restic backup through a real agent, isolation, readiness, switching, rollback |
| `TestPangolinProtection` | The recipe run by a real agent with real restic: pause, versions, unpause; the backup gate before and after a verified backup; evidence export; the recovery-path warning |
| `TestPangolinEvents` | Health alerts raised and resolved, unknown health, polled and streamed events, catching up without misses, deduplication, redaction, audit, retention, edition limits, staleness |
| `TestPangolinContainment` | Mitigations that block or require sign-in, reconcilers refusing them, restoration on revoke, fix and expiry |
| `TestPangolinOlderRelease` | Inventory, publishing, access changes, rollback and unpublishing against a /resource-only release with the older request fields |
| `internal/modules/pangolin` unit tests, `pangolintest` `TestContract` | Workload matching, Docker container parsing, label keys, component images, blueprints, redaction, refusal classification, API addresses; the contract checker |
| `TestBehindPangolin` | Core behind a Pangolin-like proxy that injects identity headers; WebSockets, CLI tokens, OIDC callbacks |

The browser suite `web/tests/pangolin.mjs` drives the pages against the stand-in (`go build ./internal/modules/pangolin/pangolintest/standin`, named by `WMI_PANGOLIN_STANDIN`). Real Pangolin installations are covered by PANGOLIN-LIVE.
