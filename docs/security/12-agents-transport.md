# Security 12: agents and transport

This workstream fixes the agent and transport findings of the 2026-10-20 audit (Mediums and Lows). Each section says what changed, what an administrator has to do, and what is left.

## Signed tasks

**Finding:** tasks from Core to agents were protected only by TLS. A TLS-terminating proxy, or a certificate mis-issued for Core's name, could send any agent any task (root on the fleet).

**Now:**
- **Signing:** Core signs every task it delivers with an Ed25519 **task key**. The key is created once, sealed in `agent_ca.task_secret`, and is separate from the agent CA key. The signature covers:
  - the task ID, the agent's ID, the kind and the deadline;
  - a hash of everything else the agent acts on: method, path, action, project, definition, headers, body and the artifact flag;
  - the artifact's SHA-256.

  The message format is `agentprotocol.TaskMessage` (`wmi-task/1`).
- **Delivery:** the public key is part of the identity Core returns at enrolment and renewal, and from a new signed `POST /agent/v1/trust` call. The agent pins the first key it receives in `identity.json` and never replaces it from a later answer. Changing the key means enrolling the server again.
- **What the agent checks before running a task:**
  - the signature, against the pinned key, for its own ID;
  - that the deadline has not passed;
  - that the task ID has not run before.

  If a check fails, the agent reports the task as refused (HTTP 403) and does not run it.
- **Artifacts:** a downloaded artifact (checkout or build archive, volume archive) must match the signed digest. The read that reaches the end of a changed archive fails.
- **Trusted authorities:** when `-ca`, `-ca-fingerprint` or Core's authority from enrolment is set, the agent trusts only that authority for Core, and no longer the system roots. `-system-roots` (`WMI_SYSTEM_ROOTS=true`) adds the system roots back. Without it, agents with a pinned authority stop connecting when Core's certificate changes to one from another authority, unless Core told them first. Install commands add `--system-roots` when the Agent Trust choice is `both` or `public`, or, with no choice, when Core's check of the command's address against the system roots succeeds (cached an hour). They drop the pinned download only when that check succeeds, and never when the choice is `pinned`:
  - **Agent Trust.** Core's `trust` answer carries a mode, `pinned`, `both` (pinned and system roots) or `public` (system roots, plus a `-ca` file), set on Settings → HTTPS ([TLS.md](../TLS.md#agent-trust)). Agents ask at start and hourly, store the mode in `identity.json`, and take it only when Core's current certificate verifies under it (asked for `public` while it does not, they take `both`), so Core cannot cut them off. The answer arrives over TLS verified against what the agent already trusts. Each signed request reports the agent's effective mode (`X-WMI-Agent-Trust`).
  - **Upgrades never narrow trust.** An identity with Core's authority but no task key was saved by an agent from before this release (1.18 or earlier), which trusted the system roots as well. The upgraded agent records `both` for it on first start.
  - **No fallback.** A certificate that fails the pinned check is never accepted because the system roots would accept it: that would undo the pin exactly when someone presents another certificate for Core's name. The agent's error names the certificate's issuer and the fix instead, and, when the system roots would trust it, the agent sends Core one signed `trust-problem` report (at most every 15 minutes) over a connection verified against the system roots. Core verifies the signature, does not record the agent as seen, and only shows **Agent can't verify Core's certificate** on the Server until the agent reaches Core again.

**Migration (verify-if-present, then enforcement):**
1. Agents enrolled before this release have no task key. They get it at their next certificate renewal, or within a day from the daily `trust` call. Until then they run tasks as before.
2. An agent with a pinned key verifies every signed task. It still accepts an unsigned task (an older Core) until it has seen one validly signed task.
3. From the first signed task on, the agent records `SignedTasks` in `identity.json` and refuses unsigned tasks for good, across restarts.
4. `-require-signed-tasks` (`WMI_REQUIRE_SIGNED_TASKS=true`) enforces from the start. A later release can make this the default.

**Since [Security 18](18-agent-trust.md#no-unsigned-window-after-enrolment-m-10):** steps 2 and 3 no longer apply. An agent requires signatures as soon as a task key is stored, and Core's trust and renewal answers are signed too.

**Rolling back:** if Core is rolled back to a version that does not sign, agents that have already seen a signed task refuse its work. Remove `"SignedTasks":true` from their `identity.json`, or upgrade Core again.

## Local certificate authority

**Finding:** the local CA had no name constraints and signed on demand for any SNI. Its cache of 100 names could be filled by random handshakes. It was valid for 10 years.

**Now:**
- **Name constraints:** new authorities carry them. The permitted names are:
  - the names Core is generated for and `TLS_HOSTNAMES`;
  - the public URL's host, Core's certificate and ACME names;
  - names registered for the local authority (internal status-page domains);
  - private suffixes: `localhost`, `local`, `lan`, `internal`, `home.arpa`, `localdomain`, `intranet`, `corp`, `private` and `test`.

  The permitted addresses are the configured IPs plus the private, loopback, CGNAT, link-local and ULA ranges. The constraints are not marked critical, for client compatibility; Go, browsers and OpenSSL enforce them anyway.
- **On-demand issuance:** only for those names (and names below them) plus registered names. A constrained authority never signs outside its constraints.
- **Cache:** the on-demand cache drops the least recently used name when full, instead of refusing new names.
- **Lifetime:** new authorities are valid for 5 years (was 10). New agent CAs are also 5 years.
- **Rotation** (`POST /api/tls/authority/rotate`):
  - `{"action":"stage","version":N}` creates a new constrained authority. Core trusts it next to the current one: `GET /api/tls/authority`, `/agent/v1/ca.pem` and the CA sent to agents carry both.
  - `activate` issues the served certificate from the staged authority and drops the old one.
  - `cancel` discards the staged authority.

  Agents pick the staged authority up within a day (`trust`), so wait at least a day before activating. Devices need the authority downloaded again. `GET /api/tls` shows `nextAuthority`, `nextAuthorityAt` and `authorityConstrained`. It warns while the authority is unconstrained.
- **Existing authorities:** they keep working without constraints until rotated. A name registered for the local authority after it was created needs a rotation, and the name's state says so.

## Netboot recovery

- **HTTPS only:** the kernel, initrd and squashfs (new optional `Squashfs` field) must be `https`. iPXE checks HTTPS certificates, but it cannot check a digest of a plain HTTP download. Whatever kernel boots runs the agent that receives restore secrets, so a digest-only option would not protect anything and is not offered.
- **Pinned downloads:** when Core's certificate is not publicly trusted, the iPXE line carries `wmi.ca=<sha256 of Core's authority>`. The recovery hook then downloads `ca.pem`, checks it against that digest, and fetches `install.sh` (and the agent) with it. It passes `--ca-file`/`--ca-sha256` on. live-config fetches the hook itself, which this cannot pin.
- **The key:** the onboarding key is still on the kernel command line, but it is limited:
  - single-use, expiring within hours;
  - bound to the server name;
  - bound to a restore job when `RestoreJob` is given (`agents.Module.RestoreJob(id)`, for the restore flow to check).

  The hook passes the key to `install.sh` in the environment, not on a command line.
- **Fingerprint check before secrets:** a recovery server always enrols **waiting for approval**. Its agent prints its identity fingerprint, which the hook also writes to the console. An administrator approves it in **Infrastructure → Servers** by typing at least the first 8 characters of that fingerprint. Until then the server receives only read requests, so no restore secrets.

## Onboarding keys

- **Not on the command line:** the install command passes the key in `WMI_ONBOARDING_KEY`, so it never appears in `ps`:

  ```sh
   export WMI_ONBOARDING_KEY='…'; curl … | sudo --preserve-env=WMI_ONBOARDING_KEY sh -s -- …
  ```

  The leading space keeps the line out of shell history where `HISTCONTROL` ignores it. `install.sh` reads and unsets the variable. `--key` still works.
- **New keys default to 1 use** in the UI.
- **Key before CSR:** enrolment checks the key (and takes a use) before Core signs the CSR.
- **Approval:**
  - Servers enrolled with a key that does not auto-approve start **waiting for approval**. They get no tags (the key's tags wait in `pending_tags`), and receive only read requests: Docker or Kubernetes GET/HEAD without a body or credentials, `stats`, `host`, `os-check`, and file channels whose signed spec is read-only. So they get no fleet or tag-matched work, no uptime plans and no restores.
  - `POST /api/agents/{id}/approve` applies the tags. Its `Fingerprint` field is required for recovery servers.
  - Keys created before this release keep approving at once. New keys take `AutoApprove` (default false). Install commands take `AutoApprove`, which is always false for recovery.
- **One server per key:** keys can name the one server (`ServerName`, with a use limit of 1) and kind (`ServerKind`) they enrol. Install commands set them from the form. A mismatch gets 403.
- **Uptime capability:** keys and install commands carry `uptime`. A server enrolled with such a key is made a vantage point by `Module.EnableVantage(ctx, tx, environmentID)` inside the enrolment's transaction. The server wires this to workstream 7's uptime hook; it is nil (skipped) until then. A server waiting for approval still gets no uptime plan.
- **Rate limit:** enrolment is limited to 20 attempts a minute per client address (`platform.ClientIP`, which honours trusted proxies). The limiter forgets the least recently seen address beyond 10,000, so it never refuses everyone.

## File channel

The Files tab's transfers and changes on agent-managed servers go through a **file channel** ([FILES.md](../FILES.md#via-agent)): an SFTP session (`pkg/sftp`) carried over the terminal WebSocket the agent opens to Core (`wmi.agent-terminal.v1`). Nothing new listens on the server, and the transport is unchanged:

- **Opening:** Core sends a signed `terminal` task with mode `files` and a `FilesSpec` (`root`, `readOnly`, `idleSeconds`). The spec is in the task body, so the signature covers it, and the agent dials back with a signed WebSocket request as for terminals.
- **Approval:** a server waiting for approval gets only `readOnly` channels (`readOnlyTask`). A read-only channel refuses every change, plain SFTP or WeManageIt extension, with 403.
- **Confinement:** the agent needs `-host-root`, and serves only the whole host root (`root` must be `/`). Every path is opened through `os.Root`, so `..` and links cannot leave the root. Changes call the same `hostinfo` functions as host tasks (`changeable` with the host root, `Mkdir`, `Rename`, `Delete`, `Chmod`, `Commit`), so the refused paths and the protected list of [Security 18](18-agent-trust.md#host-writes-with--os-updates) (`hostinfo/protect.go`: systemd, cron, the agent's own files and the other places a write would run code as root) apply to the channel too, also through links (`TestProtectedPaths`). Links and symlinks cannot be created through the channel.
- **Part and temporary files:** `os.Root` follows a link that stays inside the root even when `O_NOFOLLOW` is given, so the agent opens part files (and host writes' temporary files) itself with `openat(…, O_NOFOLLOW)` relative to the folder `os.Root` opened. It then checks the descriptor: a regular file owned by the agent's user with a single link. A part named by a symlink or a hard link, inside the root or not, is refused. Mode and owner are set through the descriptor (`fchown`, then `fchmod`), and after the rename the agent checks that the file now at the target is the one it opened; a swap is reported as 409, and nothing the agent did followed it. Tested on Linux with links inside the root (`TestPartLinksInsideRoot`, `TestPlaceSwapped`).
- **Reads:** only regular files (including `/proc` and `/sys` pseudo-files) are read. The type is checked before the open, so devices are not opened, and the open does not block (`O_NONBLOCK`), with the type checked again on the descriptor, so a FIFO cannot hang a channel or a host task (`TestReadRefusesFIFO`, `TestFIFONotRead`).
- **Writes:** content is written to a part file (`.wmi-part-…`) in the target folder and put in place by a `commit` extension that applies the `expect`, `create`, mode and owner checks of a host write. Core hashes what it sends and compares it with the agent's `hash` extension first.
- **Limits:** at most 8 open channels per agent, separate from its terminal slots; a channel closes after `idleSeconds` without requests (120 by default, at most 10 minutes). Core keeps at most one read-only and one writable channel per agent and closes them after 90 idle seconds.
- **Older agents** answer "Unknown terminal mode", and Core uses host tasks as before. A newer agent with an older Core is never asked for a channel.

## Socket proxy

- **Strict allow-list:** the setup snippet (Status → Docker sockets, and `docs/STATUS.md`) now uses `wollomatic/socket-proxy`, pinned by digest. It allows exactly the GET paths Core reads, as a path allow-list. It runs as nobody with a read-only filesystem and no capabilities.
- **New probes:** Test connection adds refusal probes for `/containers/{id}/archive`, `/export` and `/attach/ws`. Section-based proxies (`tecnativa`, `linuxserver` with `CONTAINERS=1`) pass these and now fail the test.

## Secrets at rest

- **Bound values:** `platform.Vault.SealFor(purpose, id, value)` seals with AES-GCM associated data (purpose and row ID) and a `v2:` prefix. `OpenFor` opens those, and opens older `Seal` values as legacy so the caller re-seals them. A value copied to another column or row no longer opens.
- **Migrated now:** the agent CA key, the task key and the HTTPS keys (served key, CA key, staged CA key). They are re-sealed at startup. Other modules still use `Seal`/`Open`; they can move to `SealFor` row by row the same way (follow-up). Modules added since, such as incidents, observability, compliance, certificates and versions, seal with `SealFor`.
- **`MASTER_KEY_FILE`:** points Core at an existing key: 32 raw bytes, 64 hex digits or base64. It is never created, so a missing secret fails startup instead of starting with a new key. Use it to keep the key on another volume than `$DATA_DIR/backups` (a Docker or Kubernetes secret). Without it, the key stays at `$DATA_DIR/master.key` as before. Snapshots are written to `$DATA_DIR/backups`; copy them off the host without the key.

## Per-agent "require mTLS once seen"

- **Setting:** `PUT /api/agents/{id}` takes `requireMtls`. When it is on and the agent has once connected with its client certificate (`mtls_seen`), Core refuses its requests without one. This covers a proxy that strips the certificate, or a stolen key used from elsewhere through a TLS-terminating path.
- **Where:** the Servers page has the checkbox in **Edit server**.

## API changes (for regeneration)

- **`GET /api/agents`:** items add `approved`, `pendingTags`, `fingerprint`, `recovery`, `requireMtls` and `mtlsSeen`.
- **`PUT /api/agents/{id}`:** adds `requireMtls` (optional boolean).
- **`POST /api/agents/{id}/approve`:** new, admin only. Body `{ "fingerprint": string }`.
- **`GET /api/agent-keys`:** items add `autoApprove`, `serverName`, `serverKind`, `purpose` and `uptime`.
- **`POST /api/agent-keys`:** adds `autoApprove`, `serverName`, `serverKind` and `uptime`.
- **`POST /api/agents/install`:** adds `squashfs`, `restoreJob` and `autoApprove`; the existing `uptime` is now also stored on the key. Kernel and initrd must be https. The `command` passes the key in `WMI_ONBOARDING_KEY`.
- **`GET /api/tls`:** adds `nextAuthority`, `nextAuthorityAt` and `authorityConstrained`.
- **`POST /api/tls/authority/rotate`:** new, admin only. Body `{ "action": "stage"|"activate"|"cancel", "version": int }`.
- **Agent protocol:**
  - `POST /agent/v1/trust` (signed) is new.
  - `Identity.TaskKey` is new.
  - `Task.ArtifactSHA256` and `Task.Signature` are new.
  - Enrolment can answer 403 (wrong name or kind for the key) and 429 (rate limit).

## Not done here

- **Other modules' secrets:** they still use `Vault.Seal` (no associated data). Migrating each is a small change per module.
- **The restore flow:** it still has to call `agents.Module.RestoreJob` and `Approved` before sending restore secrets to a recovery server. Approval already blocks restores, because a pending server gets no `backup` tasks.
- **Uptime plans** (workstream 7) already stop at pending servers, because `uptime-plan` is not a read task.
