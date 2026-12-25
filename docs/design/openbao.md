# OpenBao: Core add-on and secrets backend

> **Status:** Built (v1.22.0, parts a to c; built on branch `claude/ns-openbao-7845ee`), with the decisions in section 5. User docs: [Core add-ons › OpenBao](../ADDONS.md#openbao) and [bao references](../AUTOMATION-RESOURCES.md#bao-references). Phase (d) is not built.

**Changed while building:**

- **TLS certificate.** The add-on's certificate is self-signed for its address and pinned by Core, not issued from Core's local CA. That CA may be name-constrained, and pinning one certificate is narrower than trusting a CA. The encryption-in-transit check is not built.
- **Unseal Now.** The panel has an Unseal Now button, which posts the unseal route without a share.
- **Failed setup.** A failure after OpenBao is initialised returns the recovery kit with a warning, so the keys never appear in an error message.

## 1. How secrets work today (audit)

| Area | Where | How it works today |
|---|---|---|
| Master key | `internal/platform/secrets.go` (`platform.Vault`) | AES-256-GCM key in `<data>/master.key`. `Seal`/`Open`, purpose-bound `SealFor`/`OpenFor`, `Derive` for subkeys. Every stored secret below is sealed with it. (`internal/modules/encryption` is the *encryption-in-transit report*, not storage; it takes extra checks through `Sources`.) |
| Shared Values | `stack_values` (name, sealed value, `secret` flag), `internal/modules/stacks/values.go`, `internal/sharedvalues` | Instance-wide variables and secrets. **One resolver**, `sharedvalues.Resolve(bindings)`, is used by Stack bindings, Action env/SSH/connection bindings, Action secret inputs, Container values, Triggers, Backup repositories, Apps data tables and plugin `sharedValue` connection fields (through `Host.SharedValue`). Workspaces may bind only the names an admin allowed (`workspaces.MayUseSharedValues`). |
| Stack env | `stacks/configuration.go` | `EnvFile` (literal `KEY=value`, sealed with the Stack) plus `Bindings` (env name → Shared Value). Deploy records mask env and Shared Value values before keeping the sealed record. |
| Action and Procedure parameters | `actions/schema.go`, `actions/invoke.go`, `actions/scoping.go` | Inputs with `format: secret` take a **Shared Value name**, resolved at run time, masked in output, and checked against the workspace allow-list (`secretInputsAllowed`). Procedures run Actions, so they inherit this. |
| External secret backends | `internal/modules/connresources/backends.go` (MR !173), `secret_backends` table, `web/src/modules/connections/SecretBackends.tsx`, `TestSecretBackends` | **A backend abstraction already exists**: HashiCorp Vault KV v2 (token or AppRole, namespace, one mount per backend), Azure Key Vault, AWS Secrets Manager. Credentials are sealed and never returned. Each backend lists the workspaces that may use it. `$secret:<backend>/<key>#field` works **only in Automation connection resource fields**. Values are fetched per run, never stored, masked with `Jobs.Mask`, and reads fail closed. There is a "Test read" that never returns the value. |
| Plugin secrets | `plugins/store.go` (`plugin_secrets`, sealed), `plugins/credentials.go` | Plugin connection fields of type `sharedValue` are resolved through Shared Values. Core-held credentials are added by Core's relay, so handlers never see them. |
| Agent credentials | `agents/`, `certificates/` | mTLS identities issued from Core's local CA. **Out of scope here**; that is the step-ca item. |
| Add-ons | `internal/modules/addons`, `catalog/<id>/{addon.json,compose.yaml}` | Embedded catalog with digest-pinned images. Install goes through the templates deploy path. Empty `secrets` are generated as hex and sealed in `app_deployments` and the Stack. Health comes from containers only. There is no post-install lifecycle hook yet, and Core never talks to an add-on over HTTP today. |
| Backups | `backuppolicies` | Sources can be `path`, `volume`, `volumes`, `command` (stdout) or `container`, with consistency `none`, `exec`, `pause` or `stop` and pre/post exec commands. |

**Conclusion.** OpenBao speaks the Vault HTTP API, so the KV v2 client, AppRole login, sealing, masking and fail-closed behaviour all exist already. The work has three parts:
1. Make **`sharedvalues.Resolve`** and three other entry points understand references. That one change reaches nearly every place secrets are consumed.
2. Add an **OpenBao lifecycle manager** (TLS, init, unseal, Core's own AppRole, snapshots) for the add-on.
3. Add a **reference picker** and **Resolve test** to the UI.

## 2. Proposal

### (a) The add-on

**Image:** `openbao/openbao:<latest 2.x>@sha256:<index digest>`, resolved from Docker Hub (or `ghcr.io/openbao/openbao`) at build time, like the other add-ons. Category `security`; footprint 0.25 vCPU, 100–300 MB, plus a small disk for the raft data.

**compose.yaml** (outline):
```yaml
services:
  openbao:
    image: openbao/openbao:2.x.y@sha256:…
    command: ["server", "-config=/openbao/config/bao.hcl"]
    restart: unless-stopped
    ports: ["${BIND_ADDRESS}:${PORT}:8200"]
    environment: { WMI_SNAPSHOT_TOKEN: "${SNAPSHOT_TOKEN}" }   # see Backups
    configs:
      - { source: bao, target: /openbao/config/bao.hcl }
      - { source: tls_cert, target: /openbao/tls/tls.crt }
      - { source: tls_key, target: /openbao/tls/tls.key, mode: 0400 }
    volumes: [ "data:/openbao/data", "snapshots:/openbao/snapshots" ]
configs:
  bao: { content: |
      ui = true
      disable_mlock = true            # recommended with integrated storage
      api_addr = "https://${ADDRESS}:${PORT}"
      cluster_addr = "https://127.0.0.1:8201"
      storage "raft" { path = "/openbao/data"  node_id = "wmi-1" }
      listener "tcp" { address = "0.0.0.0:8200"  tls_cert_file = "/openbao/tls/tls.crt"  tls_key_file = "/openbao/tls/tls.key" } }
  tls_cert: { content: "${TLS_CERT}" }
  tls_key:  { content: "${TLS_KEY}" }
```
- **Raft storage, single node.** It is the supported storage, has built-in snapshots, and can grow to 3 nodes later (later phase).
- **TLS from the start.** At install, Core issues a server certificate for `ADDRESS` from its **local CA** (`certificates` module) and passes the certificate and key as generated secret values. Core pins that CA when it talks to Bao. The encryption-in-transit report gets an `OpenBao` check that warns if TLS is ever turned off. When step-ca lands, the issuer can switch to it.
- **New parameters:** `BIND_ADDRESS` (private address), `PORT` (8200), `ADDRESS` (the address Core and Servers use), and `UNSEAL_MODE` (`core` or `manual`).
- **New `addon.json` field `"lifecycle": "openbao"`.** The generic installer stays as it is, and only this add-on gets the manager below. Its integration state is `available`.

**Init (one click, from the add-on page once the container is healthy).** Core calls `POST /v1/sys/init` with 5 key shares and a threshold of 3, then uses the root token **only during this setup** to:
1. Enable `kv-v2` at `secret/` and the `approle` auth method. Enable a `file` audit device to stdout, so Bao's own audit reaches Service logs.
2. Create the policies `wmi-core` (create, read, update and delete `secret/data/*`, list `secret/metadata/*`) and `wmi-snapshot` (read `sys/storage/raft/snapshot`).
3. Create an AppRole `wmi-core`. Its role ID and secret ID become an ordinary **secret backend row** (`kind = 'openbao'`, `managed = true`, named `openbao`), so the existing backend code, workspace lists and Test read apply unchanged.
4. Create the snapshot token as a periodic orphan token whose **ID is the `SNAPSHOT_TOKEN` generated at install**. Bao allows a root token to set a token's ID, so no redeploy is needed.
5. **Revoke the root token.** A new one can be made later with `bao operator generate-root` and the unseal keys.

**Unseal: two options.**

| | Core-held keys (auto) | Manual |
|---|---|---|
| How | Core seals 3 of the 5 shares with the master key (`SealFor("openbao-unseal", installation, …)`). It watches `GET /v1/sys/seal-status` every 30 s and on container start events, and submits the shares to `PUT /v1/sys/unseal` when sealed. | Core holds nothing. When Bao is sealed, the add-on page shows a **Sealed** state with an "Unseal" form: an admin pastes shares one at a time, they are sent straight to Bao and never stored or logged. |
| After a reboot | Back within about 30 s, with nobody involved. | Deploys and runs that use references fail until someone unseals. |
| Security | Anyone with Core's master key **and** database can unseal Bao. Bao is then exactly as safe as Core, the same as Shared Values today. | Bao stays independent of Core: stealing Core's DB and key does not open Bao. |

**Recommendation: Core-held keys as the default, Manual as an option chosen at init.** WeManageIt deploys depend on Bao, and a server reboot should not break them. Core-held keys give no weaker protection than the Shared Values Bao is meant to replace, and anyone who wants separation can choose Manual. Either way, at init Core shows a **recovery kit** (all 5 shares) **once**, with Copy and Download and a required "I have stored these" check. The kit is the only way to recover if Core's master key is lost. Unseal events are audited as `addon.openbao.unseal`, and a seal Core did not cause raises an alert.

**Backups.** On the add-on page, a "Protect With Backups" button creates a Backup policy (normal Backups UI, editable afterwards):
- **Source:** container `openbao`, consistency `exec`, with pre-exec `sh -c 'BAO_TOKEN=$WMI_SNAPSHOT_TOKEN BAO_CACERT=/openbao/tls/tls.crt bao operator raft snapshot save /openbao/snapshots/wmi.snap'`. The `snapshots` volume is backed up, **not** the live raft directory.
- **Schedule:** daily by default, to the repository the admin picks.
- **Restore:** documented in `docs/ADDONS.md`. Reinstall the add-on, run `bao operator raft snapshot restore -force`, then unseal with the **original** shares (Core still has them if it is the same Core). A restore needs both the snapshot and the shares; the page says so. Snapshots are already encrypted by Bao's barrier, so they are useless without the shares.

### (b) WeManageIt as a client: `bao://` references

**Syntax:** `bao://<mount>/<path>#<key>`, for example `bao://secret/stacks/web/db#password`.
- It goes to the **default OpenBao backend**: the managed add-on, or the backend an admin marks *Default*.
- To use another backend, add its name: `bao://<backend>@<mount>/<path>#<key>`.
- `#<key>` is optional and defaults to `value`, matching today's `$secret:`.
- Only KV v2 is supported, read through `/<mount>/data/<path>`. Both `$secret:` and `bao://` keep working in connection resources.

**Where references are accepted (resolved at deploy or run time, never stored resolved):**

| Place | How |
|---|---|
| **Shared Values** | A new Shared Value type, **Reference**, alongside Variable and Secret. The reference is stored (sealed, like any value), and `sharedvalues.Resolve` fetches it. Because every binding goes through `Resolve`, this one change makes references work in Stack bindings, Action env, SSH and connection bindings, secret inputs, Triggers, Backup repositories, Container values, Apps tables and plugin `sharedValue` fields. The workspace allow-list already governs them. |
| **Stack env** | A value in the env editor may be `KEY=bao://…`. It is resolved when the deploy job is built, sent only in the sealed job payload, and masked. The deploy record keeps the **reference**, not the value. |
| **Action and Procedure parameters** | A `format: secret` input accepts either a Shared Value name (today) or a `bao://` reference. It is checked when the run is queued (`secretInputsAllowed` gains the backend's workspace and path rules) and resolved when it runs. |
| **Plugin settings** | Plugin connection fields of type `password` or `sharedValue` may hold a reference. Core resolves it in `plugins.resolved()` before the relay or the handler sees the value, and the stored setting stays the reference. |

**Rules:**
- **Scoping.** A backend lists the workspaces that may use it, as today. A new per-workspace **path prefix** (for example `web → secret/web/`) is checked by Core when a reference is saved and again when it is resolved. This matters because Core's token can read everything `wmi-core` allows. Instance admins may use any path.
- **Never in plaintext at rest.**
  - Values live only in memory, in sealed job payloads and in the target (container environment, process env), exactly as Shared Value secrets do today.
  - They are masked in job output (`Jobs.Mask`).
  - They are never logged, never cached across runs, and never returned by any API.
  - Each run fetches each distinct reference once, and the job log lists which references it resolved (paths only).
  - AppRole client tokens are cached in memory until half their TTL.
- **Resolve test.** A button next to every reference field, plus `POST /api/secret-references/test {reference, workspaceId}`. The answer is OK or the reason, the KV version and the time it was last updated, and **never the value or its length**. Tests are audited as `secret.reference.test`.
- **Picker.** It browses `LIST /<mount>/metadata/<path>`, which gives names only and never values, and fills in the reference. For the managed add-on, a **New Secret** button can write a value to Bao (`PUT`) without WeManageIt keeping it. That button is optional; see question 3.

### (c) An external OpenBao or Vault

External servers are the existing `secret_backends` rows:
- Kind `openbao`, or `vault`, which is identical on the wire.
- Token or AppRole login, an optional namespace, and a **new CA certificate field** for servers behind a private CA.
- The same `bao://` references, Resolve test, picker, scoping and failure rules apply.
- The only differences from the managed add-on: Core never inits or unseals an external server, and the add-on page doesn't apply. The backend's page shows *Sealed* or *Unreachable* from `sys/health`.

### (d) Later phases (outline only)

1. **Dynamic database credentials.** Use the `database` secrets engine. A reference such as `bao+db://<role>` issues a lease per deploy or run, revoked when the run ends (Actions) or renewed by Core (Stacks). Connection resources would use it first.
2. **PKI**, coordinated with **step-ca, which comes next in the queue**. The proposal: **step-ca is WeManageIt's internal CA** (agent mTLS, ACME for services, SSH certificates for Terminals). Bao's PKI engine is offered only for users' own applications, optionally as an intermediate under step-ca. Bao's TLS certificate moves from Core's local CA to step-ca once that exists.
3. **SSH certificates.** Bao's `ssh` engine signs short-lived user certificates for Terminals. This overlaps step-ca, so decide in the step-ca design which one owns it. Recommendation: step-ca owns it, and Bao only for users who already run it.
4. **Others:**
   - HA: 3-node raft across Servers.
   - Per-workspace AppRoles, so Bao itself enforces the path prefixes (defence in depth).
   - "Move to OpenBao" for existing Secret Shared Values.
   - Transit engine for Core's own master key (auto-unseal the other way round).
   - Secret rotation notifications.

### (e) Failure behaviour: Bao sealed or unreachable

- **Fail closed, before any change.** All references for a deploy or run are resolved first, in a *Resolve secrets* step. If any fails, the job fails there and nothing on the Server is touched. Running containers keep their current values, and Docker restarts reuse them because they don't call Bao.
- **Clear errors** naming the backend and the cause, with a link:
  - "OpenBao (openbao) is sealed; unseal it in Core add-ons › OpenBao"
  - "…could not reach 10.0.0.5:8200"
  - "…has no secret secret/web/db"
  - "…denied access to secret/web/db".
- **Retries.** A network error or HTTP 5xx is retried 3 times with backoff over about 10 s. Sealed, 403 and 404 fail at once.
- **With Core-held keys,** a *sealed* result triggers one unseal attempt and then one retry.
- **No fallback to a last-known value.** That would mean storing plaintext. This is deliberate, and the docs say so.
- **Visibility.**
  - Scheduled and webhook runs fail like any job, so existing job-failure alerts and notifications apply.
  - The add-on card and page show *Sealed* or *Unreachable*.
  - A new alert, *OpenBao sealed or unreachable for more than 5 minutes*, is raised.
  - The Dashboard's Core health includes it.
- **Plugins.** A relayed request whose credential reference fails answers 503 with the same message. Plugin handlers see an error and never an empty credential.
- **Loops are refused.** The OpenBao add-on's own Stack may not use `bao://` references (no circular dependency), and that is refused on save.

## 3. UI sketches

**Core add-ons › OpenBao** (live-updating; the state comes from `sys/seal-status` and `sys/health` via the live channel):
```
┌ OpenBao 2.x.y ─────────────────────────────── Core add-on ┐
│ ● Unsealed   Server web-01 · https://10.0.0.5:8200        │
│ Unseal Mode  Core-held keys      [Change Mode]            │
│ Storage      Raft, 1 node · 4.2 MB                        │
│ Backups      Daily to restic-garage · last 03:00 ✓        │
│              [Protect With Backups] (when none)           │
│ Secret backend  openbao (default) · 3 workspaces          │
│                 [Edit Access] [Open OpenBao UI ↗]         │
├───────────────────────────────────────────────────────────┤
│ Recent events: unsealed by Core 02:14 · snapshot 03:00    │
└───────────────────────────────────────────────────────────┘
States:
• Not initialised  → [Initialise] (choose Unseal mode) → Recovery kit dialog
• Sealed (manual)  → "Deploys and runs that use references fail until you
                     unseal." Share [••••••••] [Submit Share]  2 of 3
• Unreachable      → reason, last seen, link to the Stack
```
**Recovery kit dialog** (shown once): five shares in a monospace block, then [Copy] [Download], a check "I have stored these somewhere other than WeManageIt", and [Done].

**Reference picker** (opened from any reference-capable field, such as a Shared Value of type Reference, a Stack env value, an Action input or a plugin password field):
```
┌ Choose Secret ─────────────────────────────────────────────┐
│ Backend [openbao (default) ▾]    Path secret/ web/          │
│ ▸ db/            ▸ smtp/          • api-token  v3 · 2 d ago │
│ Key  [password ▾]  (keys read from metadata, values never)  │
│ Reference  bao://secret/web/db#password                     │
│ [Resolve Test]  ✓ Resolved · version 3 · 41 ms              │
│                                  [New Secret] [Cancel] [Use]│
└─────────────────────────────────────────────────────────────┘
```
The field then shows a chip: `🔒 bao://secret/web/db#password [Resolve Test] [Change]`. The value is never shown, and a successful test displays `••••••` with the version.

## 4. Build plan for phase 2 (after approval)

- **Backend:**
  - `addons/catalog/openbao` (pinned image, compose, `lifecycle`).
  - `addons/openbao.go` (TLS issue, init, unseal watcher, snapshot token, recovery kit, routes `POST /api/addons/openbao/{installation}/init|unseal`, `GET …/status`).
  - `secret_backends`: kind `openbao`, `managed`, `is_default`, `ca_cert`, per-workspace prefixes (migration 3).
  - `internal/secretref` (parse, scope check, resolve with retries), used by `sharedvalues.Resolve`, the stacks env, action secret inputs, `plugins.resolved` and connresources.
  - Shared Value type `reference`.
  - `POST /api/secret-references/test` and `GET /api/secret-backends/{id}/browse`.
  - Encryption report check and the sealed alert.
- **Web:** the add-on page panel, unseal and recovery-kit dialogs, the `SecretReference` field component with picker and Resolve Test, wired into Shared Values, the Stack env editor, Action inputs and plugin settings. Pages live-update.
- **Tests:**
  - A fake Bao HTTP API covering init, seal-status, unseal, AppRole, KV v2 data and metadata, raft snapshot and token create with ID.
  - Unit tests for parsing, scoping, retries and sealed or unreachable failures.
  - A server test: a reference in a Shared Value, Stack bindings, an Action input and plugin settings; values masked; the deploy record keeps the reference.
  - A web test of the picker and Resolve Test against the fake.
  - A dev-mode container test only if CI has Docker.
- **Docs:** `docs/ADDONS.md` (OpenBao, unseal, backup and restore) and `docs/design/openbao.md`.

## 5. Decisions (Kyle, 2026-11-01)

1. **Core holds the unseal keys.** There is no Manual mode at init. If Core's keys ever fail, for example after a restore onto a different Core, the page falls back to the manual "Submit Share" form.
2. **References always use the default backend:** `bao://<mount>/<path>#<key>`, with no `backend@` form. An external server becomes the default backend when there is no managed add-on, or when it is marked Default.
3. **New Secret is in:** the picker can write a new secret into the default backend.
4. **step-ca owns WeManageIt's internal PKI and SSH certificates;** Bao's engines are only for users' own apps.

## 6. Questions for Kyle (answered above)

1. **Unseal default:** Core-held keys by default with Manual as an option (recommended), or Manual only?
2. **Naming another backend:** `bao://<backend>@<mount>/<path>#<key>`, or always use the default backend?
3. **New Secret:** should WeManageIt be able to write new secrets into the managed Bao (the value goes straight to Bao), or stay read-only?
4. **PKI and SSH:** agree that step-ca owns WeManageIt's internal PKI and SSH certificates, and Bao's engines are only for users' own apps?
