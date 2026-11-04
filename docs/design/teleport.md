# Teleport: optional access path for Terminals, Servers, Approvals, Audit and Observe

Status: **built (unreleased)**, except T5 (Kubernetes, databases and apps through Teleport), which is later. Approved as recommended (the eleven questions in section 12). Not yet tried against a real Teleport cluster: see [As built](#as-built). User docs: [Teleport](../TELEPORT.md).

Builds on the [step-ca design](step-ca.md) (its Server SSH sessions) and the [Observability design](observability-workspace.md).

## In short

- **Teleport is an opt-in connection to an existing Teleport cluster.** Nothing changes until an administrator connects
  one. Host Shell, SSH Login (step-ca), container terminals, Approvals and Audit all keep working without it, and they
  keep working while Teleport is down.
- **It is a Core module, not a plugin** (§2). Teleport's API is gRPC over mTLS with a client certificate that renews
  every hour, terminals are opened by Core's Go terminal module, and approval kinds and Audit entries are Go-side
  hooks. The plugin runtime has none of these, and adding them would be bigger than the feature.
- **Four parts**, each one switch on the connection:
  1. **Nodes ↔ Servers.** Teleport nodes are matched to Servers (label, then hostname, then address, then by hand).
  2. **Terminals.** A fourth Terminal type, **Teleport**, next to Host Shell, SSH Login and Container. Core is the
     client through Teleport's proxy, and by default it connects **as the signed-in user** (Teleport impersonation),
     so Teleport's RBAC, recording and audit see the real person.
  3. **Access requests ↔ Approvals.** Every pending Teleport access request opens a WeManageIt Approval of kind
     `teleport`. Approving or rejecting it in WeManageIt approves or denies it in Teleport. A request answered in
     Teleport closes the Approval.
  4. **Audit and Observe.** Teleport's audit stream comes in once, with a cursor. A curated set of events goes to Audit,
     every event goes to Observe logs, and Teleport sessions are listed on the Server page with a link to Teleport's
     player.
- **Core never holds a long-lived Teleport secret.** It uses a Machine ID bot identity that `tbot` renews next to
  Core (recommended), or an uploaded identity file as a fallback. A join token or identity file is never logged or
  shown again after it is saved.
- **Relation to step-ca:** step-ca stays WeManageIt's own PKI and SSH. Teleport keeps its own CAs (it can't sign with
  an external one). The hooks the step-ca design left (a `user_cas.pub` list, login rules kept in WeManageIt, the
  generic host setup) are used only in the optional phase T5 (§9).

**Decisions I need from you** are in [§12](#12-questions-for-kyle).

---

## 1. What exists today (audit)

| Area | Where | Today | What Teleport needs from it |
|---|---|---|---|
| Terminals | `terminals/terminals.go` | Sessions live in Core's memory, with scrollback, several viewers and an idle timeout. A backend is any `terminal.Session` (Read, Write, Resize, ExitCode). The step-ca branch adds an `SSHLogins` interface and `Input.Login`. | A third backend next to the agent PTY and SSH Login. The interface fits as it is. |
| SSH client | step-ca branch `stepca/login.go` | Core runs `x/crypto/ssh` itself over an agent loopback tunnel, checks the host certificate, and wipes the key. | The same SSH client code, but over a connection to Teleport's proxy instead of an agent tunnel. |
| Approvals | `approvals/approvals.go` | An Approval belongs to a workspace and has groups, roles, disallow-self, step-up per kind and an expiry of up to 30 days. Modules add kinds with `RegisterKind(kind, Kind{Permit, StepUp, Resolved})`, as `plugin`, `compliance` and `incident` do. `respond` is private, so an approval can't be resolved from outside yet. | A `teleport` kind, plus an exported way to close an Approval with the answer given elsewhere (§5.3). |
| Audit | `audit/*.go` | One table, hash-chained and sealed (`seal.go`), forwarded to syslog, CEF or HTTP (`forward.go`). Categories are change, identity, execution, request, access, authentication and authorization. Entries come from HTTP requests or from `platform.WriteAudit`. | Entries written by a background reader, with Teleport's own actor, time and event ID kept in `details`. |
| Observe | `observability.Module.Write(ctx, source, batch)` | The writer that plugins' `ctx.logs.write` and the agent use. It adds labels the sender can't forge. | Log lines with source `teleport:<connection>`. |
| Server identity | `hostinfo/identity.go`, `inventory` | Hostname, FQDN, addresses, machine-id and SMBIOS UUID per Server. The inventory matches assets by identifier (`fqdn`, `ip`, `machine-id` …). | Matching Teleport nodes, which report a hostname, an address and labels but no machine-id. |
| Plugins | `plugins/*.go`, `pluginkit` | Deno handlers with `fetch` and WebSocket to pinned hosts (server certificate pinning only), events, assets, logs and metrics, and approval-gated handler calls. | Not enough: see §2. |

## 2. Plugin or Core

**Recommendation: a Core module** (`internal/modules/teleport` plus a thin client in `internal/teleport`), off until a
cluster is connected.

| Need | Plugin runtime today | Core |
|---|---|---|
| Talk to Teleport's Auth API | Teleport's API is **gRPC over mTLS with a client certificate**. Plugins have `fetch` and WebSocket only, with server-certificate pinning and **no client certificates and no gRPC** (`plugins/sockets.go`, `pluginkit`). Teleport's web API (`/v1/webapi`) is the web UI's private API with session cookies, so it's not something to build on. | Go client `github.com/gravitational/teleport/api` (the official client used by Teleport's own access plugins and event handler). |
| Renew the bot identity every hour | No file watch and no sealed-file store for a plugin | Core's Vault, or a file `tbot` renews (§3) |
| A Terminal backend | Plugins can't provide one | `terminal.Session`, like SSH Login |
| SSH through Teleport's proxy | No raw TCP or SSH in the sandbox | `api/client/proxy` + `x/crypto/ssh` |
| Approvals for **external** requests | Plugin approvals gate only the plugin's own handler calls (`plugins/approvals.go`) | `RegisterKind("teleport", …)` with Permit, StepUp and Resolved |
| Audit entries | Plugins write Observe logs and events, not Audit | Direct, in the sealed chain |

Building it as a plugin would first need four new plugin API features: gRPC, client certificates, terminal backends
and an Audit intake. That's more work than the feature itself, and those features would widen the sandbox for every
plugin. The plugins repo stays untouched.

**Licence check (first step of the build):** only the `api` Go module is imported. It is Apache-2.0, unlike the main
`gravitational/teleport` module (AGPL-3.0), which must **not** be imported. A CI check (`go list -deps`) will fail the
build if anything under `github.com/gravitational/teleport/lib` gets in. The `api` module brings gRPC and gogo-protobuf
into Core. That only affects Core's binary size, not the agent's size guard, but I'll report the size difference.

**Supported versions:** the Teleport majors the pinned `api` version supports (the current and previous major at build
time). The connection page shows the cluster's version and warns outside that range.

## 3. The connection and Core's identity

**Settings › Integrations › Teleport** (admin only, step-up). There can be several clusters. Each connection is one
root cluster; leaf clusters come later (question 9).

| Field | Notes |
|---|---|
| Name | for example "Teleport Prod" |
| Proxy Address | `teleport.example.org:443` (TLS routing). Core dials it directly from Core. |
| Identity | **tbot Output** (recommended) or **Identity File** (see below) |
| Approval Workspace | where access-request Approvals open. Defaults to the Default workspace, as for Compliance. |
| Use For | four switches, all **off** at first: *Servers*, *Terminals*, *Access Requests*, *Audit and Observe* |

**Identity options:**
1. **tbot Output (recommended).** The admin creates a bot (`tctl bots add wemanageit --roles=wemanageit`) and runs
   `tbot` next to Core. The page shows a ready `tbot.yaml` and a Compose service, with a Helm values snippet for
   Kubernetes installs. `tbot` writes an identity file to a volume Core reads, and renews it about every 20 minutes
   (1-hour certificates). Core reloads the file when it changes. **Core never sees the bot's join token.** The
   one-time token goes only into `tbot`'s config. On native installs, `tbot` runs as a systemd unit, and the docs give
   the unit file.
2. **Identity File (fallback, for trying it out).** Upload the output of `tctl auth sign --format=file --ttl=…`. It is
   sealed with `SealFor("teleport.identity", connectionID, …)`, never logged or shown again, and the page shows its
   expiry with an alert 3 days before. Core can't renew it.

I don't recommend Core joining as a bot itself. The join and renewal logic is in Teleport's AGPL `lib` packages, and
re-implementing the join protocol would track Teleport's internals.

**The `wemanageit` Teleport role** is shown on the page, ready to copy, and contains only what the switches turned on
need:

```yaml
kind: role
version: v7
metadata: { name: wemanageit }
spec:
  allow:
    rules:
      - { resources: [node], verbs: [list, read] }                    # Servers
      - { resources: [access_request], verbs: [list, read, update] }  # Access Requests
      - { resources: [event, session], verbs: [list, read] }          # Audit and Observe
      - { resources: [cert_authority], verbs: [readnosecrets] }       # host CA, to check node host certificates
    impersonate:                                                     # Terminals as the signed-in user
      users: ['*']
      roles: [ '{{ … the roles you allow WeManageIt to act with … }}' ]
      where: 'contains(user.spec.traits["wemanageit"], "true")'
```

Core checks the role on connect (`GetAccessCapabilities` / a dry run of each call) and shows a per-switch checklist:
*Servers ✓ · Terminals ✗ missing impersonate · …*. A switch can't be turned on while its row is red.

**Health:** Core pings the proxy every minute (from the leader replica). If it can't reach the proxy for more than
5 minutes, or the identity expires within 1 hour, it raises an Alert. The state chip on the connection shows
*Connected · v17.2 · 42 nodes*, *Identity Expiring*, or *Unreachable*.

## 4. Nodes ↔ Servers

**Read:** `ListResources(kind=node)` paged every 5 minutes, plus a `WatchEvents` stream on `node` for changes in
between, with polling as the fallback. Everything runs on the leader replica, under an advisory lock like the other
Run loops.

**Table:** `teleport_nodes(connection, node_id, hostname, addr, labels jsonb, version, server_id, match
'label'|'hostname'|'address'|'manual'|'none', first_seen, last_seen, gone_at)`.

**Matching, in order (the first unique match wins):**
1. **Label** `wemanageit/server=<server id>` on the node, a static label in its `teleport.yaml`. The page shows the
   label for each Server. This is the only match that is safe across renames.
2. **Hostname:** the node's hostname equals the Server's hostname or FQDN (case-insensitive), and exactly one
   Server matches.
3. **Address:** the node's `addr` IP equals one of the Server's addresses, and exactly one Server matches. Addresses
   are ignored when they are private and shared by several Servers.
4. **Manual:** **Map to Server** on an unmatched node. A manual mapping wins over automatic matching and is kept.

- Ambiguous nodes are never matched automatically. They show *2 Servers match* with a choice.
- A node that disappears gets `gone_at` and the label *Not seen since …*. Nothing is deleted, and the mapping comes
  back if the node returns.
- The inventory gets the identifier `teleport-node:<cluster>/<node id>` on the Server's asset, so search and the
  service map find it.

**UI:**
- **Server page › Access** card: *Teleport: node web-03 · v17.2 · labels env=prod* with **Open in Teleport ↗**, or
  *Not in Teleport*.
- **Settings › Integrations › Teleport › Nodes** tab: a table with node, hostname, mapped Server, match type and last
  seen, filtered to *Unmatched* by default once anything is mapped.

## 5. Access requests ↔ Approvals

### 5.1 From Teleport to WeManageIt

- A `WatchEvents` stream on `access_request`, with a full `GetAccessRequests` sync every minute as a safety net.
- For each request in state **PENDING**, Core opens an Approval:

| Approval field | From the Teleport request |
|---|---|
| Kind / RunID / Key | `teleport` / `<connection>:<request id>` / `request` (unique, so it opens only once) |
| Title | "Teleport Access Request: alice wants db-admin" (roles, or "3 Servers" for resource requests) |
| Description | Roles, resources (mapped to Server names and links), the requester's reason, requested duration, suggested reviewers, and whether Teleport asked for more than one review |
| Workspace | the connection's Approval Workspace (question 3) |
| Expires | the request's own expiry, capped at `approvals.MaxTimeout` |
| RequireAuth, DisallowSelf | always on |
| Groups / Roles | from **Approval Rules** on the connection: *roles or resources matching… → groups*, for example `prod-*` → SRE. If no rule matches, the connection's default approvers (the admins). |
| StepUp | on (Kind) |

- **Permit** (Kind hook) refuses a WeManageIt user who maps to the requesting Teleport user (§6.2), so nobody approves
  their own request through a second account. When suggested reviewers are set and **Only Suggested Reviewers** is on
  for the rule, only those users may answer.
- The Approvals page and the Approval dialog need no new UI. They show the kind label **Teleport** and a link to the
  request in Teleport's web UI, and they update live like every other Approval.

### 5.2 From WeManageIt to Teleport

- **Approve** → Kind `Resolved` calls `SetAccessRequestState(APPROVED)` with the reason "Approved in WeManageIt by bob:
  <message>" and the annotation `wemanageit/approver: [bob]`. **Reject** → `DENIED` the same way.
- If Teleport can't be reached, the answer is **queued** (`teleport_request_outbox`) and retried with backoff. The
  Approval shows *Not yet applied in Teleport*. If Teleport has already resolved or expired the request by the time it
  is applied, the Approval shows Teleport's state and the conflict is audited.
- **Thresholds:** setting the state directly makes WeManageIt's Approval the decision, so Teleport's own
  `thresholds` and multi-review rules don't apply to requests answered here. That is how Teleport's Jira and
  ServiceNow plugins work too. The other way is to submit a **review** as the bot (question 2).

### 5.3 Answered in Teleport

A request approved, denied or expired in Teleport (in `tctl`, the web UI, Slack and so on) closes the Approval with
that state and the responder "Teleport: <reviewer>". This needs a small exported `approvals.Module.Settle(ctx, id,
state, responder, message)`. It is the only change to the approvals module, and it does not call the kind's
`Resolved` hook, so answers don't loop between the two systems.

### 5.4 Requests started from WeManageIt (phase T5)

Outline only: when the Teleport Terminal dialog finds no allowed login (§6.3), it offers **Request Access**. That
creates a Teleport access request as the user (impersonated), with a reason. The request then comes back through §5.1
like any other. Once it is approved, Core issues the user's certificate with that request ID. **Verify in build:**
that Teleport accepts access request IDs on impersonated certificate requests.

## 6. Terminals through Teleport

### 6.1 Flow

1. **New Terminal**, Type [Host Shell | SSH Login | **Teleport** | Container]. Teleport appears only for a Server
   that is mapped to a node of a connection with *Terminals* on.
2. Core gets a user certificate (5 minutes, single use, held in memory only) from `GenerateUserCerts`:
   - **As the Signed-In User** (default, question 1): Core impersonates the mapped Teleport user. Teleport's RBAC,
     session recording, locks and audit all apply to that person, and the event records `impersonator:
     bot-wemanageit`.
   - **As WeManageIt** (optional per connection): the bot's own certificate, limited by WeManageIt's **SSH Login
     rules** from the step-ca design (the same rules table, with a *via Teleport* scope). Teleport records the bot,
     and WeManageIt's Audit records the person.
3. **Login [deploy ▾]** lists the principals in that certificate that the node's labels allow, without Teleport's
   internal `-teleport-*` principals. So the list is exactly what Teleport would allow.
4. Core dials the node **through Teleport's proxy** (`api/client/proxy` `DialHost`, TLS routing on 443). It checks the
   node's **host certificate against the cluster's host CA** (read with `readnosecrets`), runs the same SSH session
   code as SSH Login, and wipes the key.
5. From there it is a normal Terminal: scrollback, several viewers, idle timeout, live updates, closing when access is
   revoked. The session outlives the certificate, because SSH checks it only at login.
6. **Correlation:** Core reads the `session.start` event that follows, matched by user, login, node and time window
   (and by session ID if the proxy lets the client set it; verify in build). It stores the Teleport session ID on the
   Terminal, so the Terminal's info card links to **Recording in Teleport ↗** after it closes.

No agent is involved. This path works for Servers whose agent is down, and for nodes in networks only Teleport
reaches.

### 6.2 User mapping

A WeManageIt user maps to a Teleport user by one rule on the connection: **Same Username**, **Same Email** (the
default when both sign in with the same SSO), or **Trait** (`wemanageit_user` on the Teleport user). Unmapped users
see *You have no Teleport user on Teleport Prod* and can't use *As the Signed-In User*. The mapping is shown on the
user's profile.

### 6.3 Who may use it

- The usual Terminal permission on the Server, and the global *Server terminals enabled* setting.
- Teleport then decides the logins, so a person can never get more in WeManageIt than Teleport would give them.
- **Allowed Terminal Types per Server:** the step-ca branch's per-Server *Require SSH Login* switch becomes a small
  list: *Host Shell, SSH Login, Teleport* (question 4). For example, "Teleport only" for production Servers, so every
  shell there is recorded by Teleport.
- Step-up is required when the Teleport role sets `require_session_mfa`. Teleport's per-session MFA itself can't be
  met by a bot, so such nodes show *This node needs per-session MFA; use tsh* (question 5).

### 6.4 Failure behaviour

| Situation | Behaviour |
|---|---|
| Teleport unreachable | Opening a Teleport Terminal fails at once with "Teleport Prod is unreachable; use Host Shell or SSH Login". Open sessions stay up as long as the proxy connection holds. Other types are unaffected. |
| Identity expired | The same, plus an Alert. |
| User locked in Teleport | Teleport refuses the certificate. The message says so. |
| Node gone | The Teleport type disappears from the dialog for that Server. |

## 7. Audit and Observe

**Reading:** `SearchEvents` in ascending order with Teleport's `startKey` cursor, every 15 s, on the leader replica.
The cursor and the last 10 000 event UIDs are kept in `teleport_event_cursor`, so a restart neither loses nor repeats
events. At first connection Core reads back **24 hours** (question 6).

**Audit (curated, default on with *Audit and Observe*):**

| Teleport events | Audit action | Category |
|---|---|---|
| `user.login` (success and failure) | `teleport.user.login` | authentication |
| `session.start`, `session.end`, `session.join` | `teleport.session.*` | access |
| `exec`, `scp`, `sftp`, `port` | `teleport.exec`, … | access |
| `access_request.create`, `.review`, `.update` | `teleport.access_request.*` | authorization |
| `user.*`, `role.*`, `lock.*`, `bot.*`, `join_token.*` | `teleport.<type>` | identity / change |

- Actor: `teleport:<user>`, with `actorId` = the mapped WeManageIt user when there is one.
- Resource: the mapped Server's key, or `teleport-node:<id>`.
- Details: the event with Teleport's time, UID, cluster, impersonator, login and session ID, after WeManageIt's
  existing audit redaction.
- Entries go into the normal sealed chain, so forwarding to SIEMs picks them up with no extra setup.
- High-volume events (`cert.create`, `session.command`, `session.network`, `session.disk`, `app.session.chunk`) stay
  out of Audit. A setting (*Curated · All · None*) can widen or narrow this.

**Observe:** every event becomes a log line through `observability.Module.Write` with source `teleport:<connection>`.
- Labels: `event`, `user`, `login`, `cluster`, `outcome`, and `wmi_environment` for mapped Servers, so the Server's
  logs and Explore's "related" links include Teleport activity without any setup.
- The body is the event JSON.
- A built-in **Teleport** dashboard template: logins and failures, sessions per Server, access requests by state, and
  top users.
- Teleport's own Prometheus metrics (its `diag_addr`) are left to the existing scrape paths (agent local scrapes or the
  Alloy collector). The page says how.

**Session list:** the Server page's Access card gets **Teleport Sessions** (from the `session.end` events: who, login,
when, duration, **Recording ↗** to Teleport's player). WeManageIt doesn't copy recordings. In-app playback is phase
T5 (question 7).

**WeManageIt's own Audit entries:**

| Action | When |
|---|---|
| `teleport.connection.create`, `.update`, `.disconnect` | Connection changes (step-up). Disconnect keeps nodes, mappings and history (no permanent deletes). |
| `teleport.node.map`, `.unmap` | Manual mappings |
| `teleport.approval.apply`, `.apply.failed`, `.conflict` | An Approval's answer applied in Teleport, or not |
| `teleport.rule.create`, `.update`, `.delete` | Approval Rules |
| `terminal.open` (existing) | Gains `type: teleport`, `as: user|wemanageit`, the login, the node and the Teleport session ID |

Secrets are never logged or shown: identity files, certificates' private keys, and any join token in a `join_token.*`
event's details (redacted).

## 8. UI (Title Case for titles, buttons, tabs and menu items; every page and dialog live-updates through `useLive`)

**Settings › Integrations › Teleport** (a settings-catalog entry and `useSettingsCard`, in line with the settings
revamp, !238):
```
┌ Teleport Prod ────────────────────────── ● Connected · v17.2 ┐
│ Proxy     teleport.example.org:443                           │
│ Identity  tbot Output · renewed 4 min ago · expires in 56 min │
│ Role      Servers ✓  Terminals ✓  Access Requests ✓  Audit ✓ │
├ Use For ─────────────────────────────────────────────────────┤
│ Servers          [On]   38 of 42 nodes mapped · [Nodes]      │
│ Terminals        [On]   Connect As [Signed-In User ▾]        │
│                         User Mapping [Same Email ▾]          │
│ Access Requests  [On]   Workspace [Default ▾] · [Approval Rules] │
│ Audit and Observe [On]  Audit [Curated ▾] · last event 3 s ago │
├──────────────────────────────────────────────────────────────┤
│ [Copy Role] [tbot Setup] [Disconnect]                        │
└──────────────────────────────────────────────────────────────┘
```
- **Connect Teleport** dialog: name, proxy address, identity (tbot setup with copyable config and Compose service,
  then *Waiting for the identity file…* live; or upload), then the role checklist.
- **Nodes** tab: table with **Map to Server** and **Unmap**.
- **Approval Rules** dialog: rules table with New Rule.
- **Server page › Access** card: node, labels, Teleport Sessions, Open in Teleport.
- **New Terminal** dialog: Type Teleport, Connect As (when the connection allows both), Login.
- **Approvals:** kind label Teleport, link to the request, and *Not yet applied in Teleport* when queued.

## 9. Relation to step-ca

- **step-ca stays the owner of WeManageIt's PKI and SSH.** Teleport keeps its own user and host CAs, because it can't
  sign with an external CA. The two sit side by side as separate access paths.
- **Shared pieces from step-ca, used as designed:**
  - The Core SSH client session code: SSH Login and Teleport differ only in how the connection is made and how the
    host key is checked.
  - The SSH Login rules table, for *As WeManageIt* mode.
  - The per-Server terminal-type switch.
- **Phase T5 (optional, question 8): Trust Teleport's User CA on Servers.** For Servers already set up with
  `install.sh --ssh-certificates`, Core adds Teleport's user CA to `/etc/ssh/wemanageit/user_cas.pub`, using the
  `ssh-host` task from the step-ca branch. Teleport can then reach those Servers as **agentless OpenSSH nodes**, with
  no Teleport agent on them. Principals keep coming from WeManageIt's principals files.
- Teleport's own proxy TLS can come from step-ca through ACME. That is Teleport-side configuration, documented, not
  built.
- **Ordering:** T1–T4 don't need step-ca. Merged after step-ca, T2 reuses its SSH session code and rules. If Teleport
  is built before step-ca merges, T2 carries a copy of the session code and the integration merge removes it.

## 10. Build plan (after approval), one branch, commits in this order

| # | Commit / phase | Contents |
|---|---|---|
| T1 | **Connection, identity and nodes** | Licence and dependency check (`api` module only, CI guard against `teleport/lib`). `internal/teleport`: a `Cluster` interface (Ping, ListNodes, WatchNodes, AccessRequests, SetRequestState, SearchEvents, UserCerts, HostCAs, DialHost) with the real `api` client behind it and an in-process fake (`teleporttest`). Module, schema, identity file watch and sealed upload, role checklist, health and Alerts. Nodes ↔ Servers matching, the Nodes tab and the Server Access card. Routes, spec, clients and the settings card. |
| T2 | **Terminals** | The Teleport backend for `terminals` (beside `SSHLogins`), impersonation and user mapping, logins from the certificate, host CA checks, session correlation, allowed terminal types per Server, and the New Terminal dialog. |
| T3 | **Access requests ↔ Approvals** | The `teleport` kind (Permit, StepUp, Resolved), `approvals.Settle`, Approval Rules, outbox and retries, mirroring answers made in Teleport. |
| T4 | **Audit and Observe** | Event cursor and dedup, the curated Audit mapping, Observe log writing, the Teleport Sessions list and the dashboard template. |
| Docs | `docs/design/teleport.md` (this design plus an "As built" list), `docs/TELEPORT.md` (setup: role, tbot, mapping) | |
| T5 | **Later, outline only** | Request Access from the Terminal dialog, Trust Teleport's User CA on Servers, leaf clusters, in-app session playback, and Join Server to Teleport (a one-click node join token plus install through the agent). |

**Tests:**
- `teleporttest` fake: nodes, watches, access requests, events with cursors, user certs with impersonation rules,
  a host CA, and a proxy that hands `DialHost` to an in-process `x/crypto/ssh` server trusting the fake's user CA.
- Matching: label, hostname, address, ambiguity, manual override, gone and back.
- Terminals: end-to-end as user and as WeManageIt; refusal for an unmapped user; a login that is not in the
  certificate; a bad host certificate; Teleport down; per-Server allowed types.
- Approvals: open once per request; approve and reject applied; Permit refuses self-approval; answers made in Teleport
  close the Approval without looping; queued while down; conflict on expiry.
- Audit and Observe: cursor resume without duplicates, the curated filter, redaction of `join_token.*`, labels on
  mapped Servers.
- Server route and audit tests; web unit tests for the connection card, the Nodes tab and the dialog.
- Each phase is checked with go vet, go build and go test plus the web build and unit tests.

**Not possible here:** a test against a real Teleport cluster. Docker is not installed on this machine, and a cluster
needs a proxy, auth and node. The fake follows the `api` types exactly. Before release, I'd ask you to run the setup
once against a real cluster (question 10).

## 11. What does not change

- Without a connection: no tables are read, no loops run, no UI appears beyond the empty **Connect Teleport** card, and
  no Terminal type, Approval kind or Audit entry changes.
- With a connection that is down: every existing feature behaves as before. Only Teleport Terminals and the
  Teleport-to-WeManageIt sync wait.
- Agents, the agent protocol and its size guard: untouched.

## 12. Questions for Kyle

1. **Whose identity Teleport Terminals use:** **As the Signed-In User** through impersonation (recommended: Teleport
   records the real person and its RBAC applies), with **As WeManageIt** (the bot, limited by SSH Login rules) as an
   option per connection? Or only one of them?
2. **Approving in WeManageIt:** set the request's state directly (recommended, as Teleport's Jira and ServiceNow
   plugins do; WeManageIt's Approval is the decision and Teleport's thresholds don't apply), or submit a review as the
   bot, so Teleport's thresholds still count it as one review?
3. **Approval workspace:** one per connection (recommended, as Compliance does), or the workspace of the requested
   Server when a resource request names exactly one?
4. **Per-Server terminal types:** turn step-ca's *Require SSH Login* switch into an *Allowed Terminal Types* list (Host
   Shell, SSH Login, Teleport), so a Server can be "Teleport only"?
5. **Nodes that require per-session MFA:** show them as "use tsh" (recommended for v1), or plan WebAuthn
   pass-through from the browser later?
6. **Backfill:** read 24 hours of Teleport events at first connection (recommended), none, or a chosen range?
7. **Recordings:** link to Teleport's player only (recommended for v1), or plan in-app playback (T5)?
8. **T5 Trust Teleport's User CA on Servers:** worth planning (agentless Teleport access to Servers set up for SSH
   certificates), or leave it out?
9. **Leaf clusters:** root cluster only for v1 (recommended)?
10. **Real-cluster check:** can you run one setup against your Teleport cluster before release, or should I plan a
    disposable Teleport Stack (Community Edition image) for testing once Docker is back? Note: Teleport Community
    Edition binaries have their own licence terms, which is another reason I don't propose shipping Teleport itself as
    a Core add-on.
11. **Order:** build T1–T4 on this branch now (T2 then reuses step-ca's code after the integration merge), or wait for
    step-ca to merge into main first?

## As built

What differs from the design above, and what is not done:

- **Polling, not a watch stream.** Access requests are read every 15 seconds and the audit log every 15 seconds (`SearchEvents`, oldest first), rather than through `WatchEvents`; nodes every 5 minutes, health every minute and the Use For checks every 10 minutes. Polling survives proxy restarts and needs no extra role rules; a watch can replace it later.
- **The audit log cursor** is the newest event's time plus the UIDs read at about that time (kept up to 2000), so events with the same timestamp across pages are neither lost nor read twice. A new connection reads the last 24 hours.
- **User mapping** is by email (default) or username only; a Teleport trait mapping is not built.
- **As WeManageIt** uses Core's own identity's logins, narrowed to the connection's service logins when any are set.
- **Terminal types per Server** are two restrictions, **Host shells** and **Teleport terminals**, next to the existing **Terminals and commands** (which still refuses both), rather than a list of allowed types.
- **Session correlation**: a Teleport Terminal is linked to Teleport's `session.start` for the same node, login and user within two minutes of opening; the Server's session list then links the recording.
- **Teleport card placement**: the Teleport card is on **Settings** next to OpenTelemetry (Integrations lists plugins); the Server card is on **Hosts**, shown only while a Teleport node is matched to the Server.
- **Answers from Teleport** close the Approval through `approvals.Settle` (new), which records the Teleport reviewer as responder and does not apply anything back.
- **Not done**: a check against a real Teleport cluster (Kyle, later; the tests use an in-memory cluster, `internal/teleport/teleporttest`), T5, and leaf clusters (root cluster only).
- **Licence guard**: `TestNoTeleportLibDependency` fails if anything imports `github.com/gravitational/teleport` outside its Apache-2.0 `api` module.
