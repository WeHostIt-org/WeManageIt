# step-ca: Core add-on for agent mTLS and SSH certificates

> **Status:** Built (next-steps release). User docs: [Core add-ons › step-ca](../ADDONS.md#step-ca).

Approved on 2026-11-01 with the answers recorded in §13 and §14. Built on branch `claude/ns-step-ca-19a5c0`.

**As built, where it differs from the design below:**

- Core configures step-ca by writing its `ca.json` through the Docker archive API (which reaches the Server through its agent) and restarting it, not through step-ca's Admin API. The file holds only Core's two JWK provisioners, `wmi-agents` and `wmi-ssh`; the one `step ca init` makes is dropped.
- The Compose definition runs its own entrypoint: the image's prints the generated password to the log. The password is the installation's generated `PASSWORD` and appears only in the recovery kit.
- step-ca 0.30.2. The add-on has no `lifecycle` field: its page shows a Set Up step-ca panel instead.
- Core's agent certificates carry the URI `urn:wemanageit:<instance>:agent:<id>` beside the agent ID.

## 1. How certificates work today (audit)

| Area | Where | How it works today |
|---|---|---|
| Agent authority | `agents/module.go` `New`, table `agent_ca` | One self-signed **Ed25519** CA, "WeManageIt agent CA", created on first start, **valid 5 years**. Its key is sealed with the master key (`SealFor("agents.ca", "agent_ca", …)`). There is **no rotation** for it. |
| Agent identity | `agents/module.go` `issue`, `enroll`; `internal/agent/client.go` `enroll`, `renew` | The agent makes an Ed25519 key and CSR. Core signs a client-auth certificate with **CN = the agent ID**, valid **30 days**. The serial is stored in `agent_certificates(serial, agent_id, expires_at)`. The agent calls `POST /agent/v1/renew` with a new CSR once fewer than **7 days** are left (the threshold is in the agent). After a renewal the old serials stay valid for **15 minutes**. |
| Request auth | `agents/transport.go` `verify` | Every agent request is **signed** with the identity key and carries the certificate, a timestamp and a nonce. Core checks: the chain to `m.ca`, the Ed25519 signature, a fresh nonce, the **serial row in `agent_certificates`** (not expired), and that the agent is not revoked. With mTLS, the TLS peer must be the same agent. With `require_mtls`, a request without a client certificate is refused once mTLS has been seen. |
| mTLS handshake | `certificates.TLSConfig` → `ClientCAs` (`agents.ClientCAs`) | A handshake that offers `AgentALPN` is asked for a client certificate (`VerifyClientCertIfGiven`) against a pool that holds only `m.ca`. The agent sends **only its leaf**: `identity.Certificate` is one DER. |
| Revocation | `agents.revoked`, `agent_certificates` | Revoking a Server is immediate, because **every request checks the database**. There is no CRL or OCSP, and none is needed for Core itself. |
| Core's HTTPS | `certificates` module | This is separate: a local CA with two-step `Rotate`, Let's Encrypt, or an uploaded certificate. Agents pin it through `CoreCA` / Agent Trust. **Out of scope** except in phase C (§10). |
| Terminals | `terminals`, `internal/agent/terminal.go`, `internal/terminal/shell_unix.go` | A host terminal is a **PTY spawned by the agent as the agent's own user**, root for a systemd agent, and only with `-terminal` (which sets `ProtectSystem=false`). WeManageIt audits who opened it. On the Server it is an anonymous root shell. |
| SSH elsewhere | `actions/ssh.go` | SSH runtimes for Actions use a password or private key from a Shared Value, with an optional pinned host-key fingerprint. |
| Agent sandbox | `deploy/wemanageit-agent.service` | `ProtectSystem=strict`, so it can write only `/var/lib/wemanageit-agent`. **The agent cannot touch `/etc/ssh` today.** |

**Two findings that matter for this design:**
1. **The agent CA has a cliff.** `issue` refuses any certificate that would outlive the CA ("agent CA requires replacement"). So for the **last 30 days of the CA's 5 years, every renewal and every enrolment fails**, and all Servers drop off when the CA expires. Installations from 2022–2023 reach this first. step-ca fixes it (§4). It is also worth a small stand-alone fix on main (rotation of the built-in CA), offered as a follow-up.
2. **Verification never needs to call the issuer.** Core checks agent certificates against an in-memory pool plus its own database. That is why step-ca can be added without any Server depending on it to stay connected (§8).

## 2. Proposal in one paragraph

step-ca runs as a normal Core add-on (a Stack on a Server, digest-pinned image, `"lifecycle": "step-ca"` like OpenBao's manager). Core configures it through step-ca's Admin API and acts as a **registration authority**: agents keep talking only to Core, with **no protocol change**, and Core forwards their CSRs to step-ca using its own provisioner. Core trusts step-ca's root and intermediate **before** it hands out any certificate from it. Servers move over one by one at their normal renewal, and the built-in authority stays trusted until no Server uses it. step-ca's SSH CA issues **host certificates** for Servers and **5-minute user certificates** for a new Terminal mode, **SSH Login**. In that mode Core is the SSH client end-to-end through the agent, and people log in as real Unix users with an audit trail on the Server itself. step-ca owns WeManageIt's internal PKI and SSH. OpenBao's PKI is only for users' own apps (Kyle decided this in the OpenBao design, 2026-11-01).

## 3. The add-on

**Image:** `smallstep/step-ca:<latest 0.x>@sha256:<index digest>`, resolved at build time like the others. Category `security`. Footprint about 0.1 vCPU, 30–80 MB, and under 100 MB of disk (Badger DB plus certificates).

**compose.yaml** (outline):
```yaml
services:
  step-ca:
    image: smallstep/step-ca:0.x.y@sha256:…
    restart: unless-stopped
    ports: ["${BIND_ADDRESS}:${PORT}:9000"]
    environment:
      DOCKER_STEPCA_INIT_NAME: "WeManageIt ${INSTANCE_NAME}"
      DOCKER_STEPCA_INIT_DNS_NAMES: "${ADDRESS},localhost,step-ca"
      DOCKER_STEPCA_INIT_PROVISIONER_NAME: "wmi-admin"
      DOCKER_STEPCA_INIT_SSH: "true"                 # also creates the SSH user and host CAs
      DOCKER_STEPCA_INIT_REMOTE_MANAGEMENT: "true"   # Admin API, so Core configures it without editing files
      DOCKER_STEPCA_INIT_PASSWORD_FILE: /run/secrets/password
    secrets: [password]
    volumes: ["step:/home/step"]
    healthcheck: { test: ["CMD", "step", "ca", "health"], interval: 30s }
secrets:
  password: { environment: PASSWORD }   # generated (32 bytes, hex) and sealed like other add-on secrets
volumes: { step: {} }
```
- **Keys.** The root, intermediate and SSH CA keys are generated **inside the container** on first start, encrypted with `PASSWORD`, and never sent to Core. Core holds the password, sealed, because step-ca needs it to start unattended. **Honest limit:** someone with Core's master key, its database **and** the step-ca volume can reach the CA keys. That is still better than today, where Core's database and master key alone are enough.
- **Parameters:** `BIND_ADDRESS` (default 127.0.0.1), `PORT` (9000), `ADDRESS` (how Core reaches it), `INSTANCE_NAME`.
- **How Core reaches it** (question 7): **Direct** to `https://ADDRESS:PORT` (recommended), or **Through the Server's agent**, which uses the existing `agents.Relay` to `127.0.0.1:9000`, for an add-on on a Server that Core cannot reach.
- **Pinning step-ca's TLS.** After the first healthy start, Core reads the root fingerprint over a **trusted channel**: an agent exec of `step certificate fingerprint /home/step/certs/root_ca.crt` in the container. Core pins it and never trusts `/roots` on first use.

**Init (one click on the add-on page once healthy; Kyle sees it as Initialise)**. Core, using the `wmi-admin` provisioner whose key it decrypts with the password:
1. Creates two provisioners through the Admin API, each with a **Core-generated JWK key** that is sealed in Core (`SealFor("stepca.provisioner", installation, …)`). Only the public half goes to step-ca.
   - `wmi-agents` (X.509): a client-auth template, CN = agent ID plus a URI SAN `urn:wemanageit:<instance-id>:agent:<agent-id>`. A **policy** allows only that URI namespace, so nothing this provisioner signs can pass as a web server. Claims: default 30 d, minimum 14 d, maximum 30 d.
   - `wmi-ssh` (SSH): user certificates (default 5 min, maximum 1 h) and host certificates (default 30 d).
2. Turns on step-ca's **passive revocation** DB (Badger, the default) so revocations Core reports are recorded.
3. Records the root and intermediate (X.509), and the SSH user and host CA public keys, in `stepca_state`.
4. Leaves both **Use For** switches **off**. Initialising changes nothing for Servers.

**Backups.** A "Protect With Backups" button, as for OpenBao, creates a Backup policy: source the `step` volume, consistency `pause` (Badger is crash-consistent), daily. The page says a restore needs **the volume and the password**. The password is in Core; a **recovery kit** with the password and root fingerprint can be downloaded once at init (question 8).

## 4. Agent certificates: trust bootstrap and migration (no Server loses its connection)

**Data:**
- New table `agent_trust_anchors(id, source 'built-in'|'step-ca', role 'root'|'intermediate', pem, fingerprint, not_after, state 'active'|'retired', added_at, retired_at, retired_by)`. It is seeded with the built-in `agent_ca` as `built-in/root/active`.
- `agent_certificates` gets `issuer text NOT NULL DEFAULT 'built-in'` and `issued_at`.
- The verification pools (`verify` roots and intermediates, and `ClientCAs`) are built from the **active anchors** instead of `m.ca`. Every Core replica reloads them on a live event and every minute.

**Steps:**

| Step | What happens | Why no Server drops |
|---|---|---|
| 1. Install and Initialise | As in §3. | Nothing about agents changes. |
| 2. **Trust** (automatic when *Agent Certificates* is turned on) | Core adds step-ca's root and intermediate as active anchors. **Issuing stays built-in until every live Core replica reports the new anchor version** (via the `core_replicas` heartbeat). | No certificate from step-ca exists before every Core can verify it. |
| 3. **Issue** | `issue()` gains an issuer switch. With step-ca: Core mints a one-time token (5 min) for `wmi-agents`, calls `POST /1.0/sign` with the agent's CSR, and keeps the leaf. **Core puts the intermediate into the pools**, because older agents send only the leaf. The serial goes into `agent_certificates` with `issuer='step-ca'`. Enrolment uses the same path. | The agent protocol is unchanged. **Old agents need no upgrade**: they parse only `NotAfter`, and their key stays Ed25519. |
| 4. **Move over** | Each Server moves at its normal renewal: within **23 days** for 30-day certificates. A **Renew Now** hint (new optional `Identity.RenewBy`) lets new agents move at once, and the add-on page has "Move One Server" or "Move by Tag" as a pilot. Asleep and async Servers move when they next check in. | The 15-minute overlap and retries are as today. A Server that has not moved keeps its built-in certificate, which is still trusted. |
| 5. **Retire the built-in authority** | Manual only, with step-up, and **enabled only when 0 non-revoked Servers hold an unexpired built-in certificate**. Before that the button lists the Servers that would drop. Retiring sets the anchor `retired`; the key stays sealed (no delete), so it can be reactivated. | It is never automatic, and the count is shown live. |
| Roll back | Turning *Agent Certificates* off sends renewals to the built-in authority again (while it is not retired). step-ca anchors stay trusted until the last certificate from them expires. | Both directions keep trust a superset of what is issued. |

**Verify in build (risk):** that step-ca's X.509 signer accepts an **Ed25519 subject key** in the CSR. I expect it does (step supports OKP keys), but if not, new agents would move to P-256 keys and old ones stay on the built-in authority until upgraded. I will check this first, before any other code.

## 5. Rotation

- **Agent leaves:** 30 days by default (question 1). Old agents renew below 7 days, hard-coded. New agents renew at **one third of the lifetime left**, so a 14-day option works for them; the setting refuses 14 days while any connected agent is older than the version with this change.
- **Intermediate** (step-ca default 10 y): when it expires within 1 year, the page offers **Rotate Intermediate**. It uses the same "trust first, then issue" order: the new intermediate is added as an anchor, all replicas confirm, step-ca switches (Admin API, or a container restart with the new key), and the old intermediate retires when its last leaf expires.
- **Root:** this is rare. Same flow, with dual trust like the migration in §4.
- **The cliff from §1** is gone with step-ca, since anchors rotate. Without step-ca it remains (a follow-up on main).
- **SSH host certificates:** 30 days, renewed by Core at one third left. **SSH user certificates:** 5 minutes and single use, so they never rotate.

## 6. Revocation

- **Revoke Server** (existing) stays authoritative and immediate: every request checks the database. In addition, Core calls step-ca `POST /1.0/revoke` for each unexpired serial with reason `cessationOfOperation`, so step-ca's DB and later relying parties (Teleport, §9) see it. If step-ca is down, the revoke in WeManageIt still happens, and the report to step-ca is queued and retried; the Server page shows "Revocation not yet reported to step-ca".
- **Compromised Server key:** Revoke Server and re-enrol, as today. This is shown on the Server's Identity card.
- **Compromised intermediate:** "Distrust" on the anchor, with step-up. It shows the number of Servers that would drop, then forces those Servers to renew with the next anchor (new agents get `RenewBy`, old agents need the built-in authority still active or re-enrolment).
- **SSH user certificates** last 5 minutes and are bound to `source-address`, so they don't need revoking. **SSH host certificates:** Remove SSH Certificates on the Server (§7) plus a revoke in step-ca.
- No CRL or OCSP is used by Core. step-ca's CRL endpoint can be turned on later for other consumers.

## 7. SSH certificates and Terminals

**Goal:** a Terminal that logs in as a **real Unix user** on the Server, checked by sshd, logged in `auth.log` with the WeManageIt user and session, and without a standing key or password anywhere.

**Host setup (per Server, opt-in, step-up):**
- The agent's sandbox cannot write `/etc/ssh`, and it should not edit sshd's configuration by itself. So setup is **one explicit command the admin runs on the Server**, shown in a dialog: `install.sh --ssh-certificates` (it also works on an existing install). It:
  - Writes `/etc/ssh/sshd_config.d/50-wemanageit.conf`, containing `TrustedUserCAKeys /etc/ssh/wemanageit/user_cas.pub`, `HostCertificate /etc/ssh/wemanageit/ssh_host_ed25519_key-cert.pub` and `AuthorizedPrincipalsFile /etc/ssh/wemanageit/principals/%u`.
  - Checks it with `sshd -t` and rolls back on failure. It needs OpenSSH 8.2 or later with `Include`, and refuses with a clear message otherwise.
  - Adds an agent drop-in with `ReadWritePaths=/etc/ssh/wemanageit` and permission to reload `ssh.service`.
  - **Changes no existing authentication.** Keys and passwords keep working, so nobody is locked out.
- After that, the agent (new task `ssh.host`) sends the host's public key. Core gets a host certificate from `wmi-ssh` (principals: the Server name, its hostname and its addresses). The agent writes it with the user CA and principal files, and reloads sshd. At setup Core also pins the host key fingerprint, as a fallback (§8).
- `user_cas.pub` is a **list**, so Teleport's user CA can be added later (§9).

**Who may log in as whom:** **SSH Logins** in Settings › Terminals: a list of rules *(user, group or role) → Unix logins, on Servers with tags…*. Core writes the matching principals files on each Server. `root` is not allowed unless a rule names it explicitly (question 6).

**Flow (Terminal › New › SSH Login):**
1. The user picks a Server and one of the logins they are allowed. Core checks the Terminal permission and the rule (and step-up when the rule asks for it).
2. Core makes an **ephemeral Ed25519 key in memory** and gets a user certificate from `wmi-ssh`:
   - valid 5 minutes
   - principal = the login
   - `KeyID = wmi:<user-id>:<terminal-session-id>`
   - `source-address 127.0.0.1,::1`
   - `permit-pty` only, with no agent or port forwarding.
3. **Core is the SSH client** (recommended, question 4). The agent opens a raw byte tunnel to `127.0.0.1:<ssh port>` over the existing signed terminal WebSocket (new terminal mode `tcp`, which only allows the loopback port set for the Server). Core verifies the **host certificate** against the SSH host CA and the Server's principal, authenticates, and wipes the key. The private key **never leaves Core**, and the agent sees only encrypted bytes.
4. From there it is a normal Terminal: scrollback, several viewers, idle timeout, live updates. The session outlives the 5-minute certificate, because SSH checks it only at login.
5. Container agents need host networking to reach the host's sshd. The page says so when that's missing.

**Host Shell stays** as an option for each Server. A new per-Server setting, **Require SSH Login**, turns Host Shell off where SSH Login is set up (question 9).

**Later (phase C, outline):** SSH runtimes for Actions can use `certificate: true` instead of a key (a certificate per job, at most the job's timeout, with host checks against the host CA). There is also **Get SSH Certificate** in the user menu, which signs the user's own public key for N hours for SSH from their laptop, the way Teleport does.

## 8. Failure behaviour when step-ca is down

| Situation | Behaviour |
|---|---|
| **Existing connections** | **Unaffected.** Verification uses Core's pools and its database, never step-ca. |
| **Agent renewal** | 3 tries with backoff over about 10 s. If they fail **and the built-in authority is still active**, Core issues from it and logs `agent.certificate.fallback`. If it is retired, Core answers 503 "Certificate authority unavailable", and the agent retries on its normal loop with at least 7 days of margin. |
| **Enrolment** | The same as renewal. The install command shows a clear error and is safe to rerun. |
| **Alerts** | *step-ca unreachable for more than 5 minutes*, and *N Servers' certificates expire within 3 days and could not be renewed* (critical). The add-on card and the Dashboard's Core health show it. |
| **SSH Login** | Fails before anything is sent, with "step-ca is unreachable; use Host Shell or try later". Open sessions are unaffected. |
| **SSH host certificate renewal** | Retried daily. If the certificate expires, Core falls back to the **pinned host key** so Terminals keep working, and the Server shows "Host certificate expired". |
| **step-ca lost with no backup** | Reinstall, which gives a new root. Core trusts old and new anchors side by side (§4), and Servers move at their next renewal. Nobody drops while the old leaves are valid. |
| **Dependency loops** | step-ca's own Stack never needs step-ca. Its password is a Core-sealed add-on secret, **never a `bao://` reference**, because OpenBao's TLS may come from step-ca. A loop is refused on save. |

## 9. How it relates to OpenBao and Teleport

**OpenBao:**
- **step-ca owns WeManageIt's internal PKI and SSH certificates** (agent mTLS, host and user SSH certificates, and later Core's and add-ons' TLS). Bao's `pki` and `ssh` engines are offered only for users' own apps. This is the decision recorded in `openbao-design.md` §5.4.
- **Bao's listener certificate:** the OpenBao design issues it from Core's local CA at install. Once step-ca is in use, renewals switch to step-ca (phase C, through ACME or the `wmi-agents`-style JWK path with a server template).
- **No boot-time coupling:** Bao does not need step-ca to start (its certificate lasts 30 days or more), and step-ca never needs Bao.

**Teleport, later, built on this:**
- Teleport has its own user and host CAs, and it can't sign with an external CA. So this design keeps the parts Teleport can share:
  - `user_cas.pub` is a **list**, so Teleport's user CA can be added.
  - Login rules and principals live **in WeManageIt**, not in step-ca, and can be mirrored to Teleport roles.
  - `KeyID` is a stable `wmi:<user>:<session>` convention for audit correlation.
  - The host setup command is generic about SSH trust.
- Teleport's own TLS (proxy, auth) can come from step-ca through ACME, and step-ca's revocation records (§6) become useful to it.
- Nothing here needs to change when Teleport arrives. It becomes another **access path** next to Host Shell and SSH Login.

## 10. UI (Title Case for titles and buttons; every page and dialog live-updates through `useLive`)

**Core add-ons card:** step-ca, Security, with a state chip: *Not Initialised*, *Ready*, *Unreachable*, or *Agent Certificates: 31 of 40 Servers*.

**Core add-ons › step-ca page:**
```
┌ step-ca 0.x.y ──────────────────────────────────── Core add-on ┐
│ ● Ready   Server sec-01 · https://10.0.0.7:9000                │
│ Root      WeManageIt prod · SHA256 3f:9a:…:c1 [Copy]           │
│ Intermediate  expires 2036-11-01 · [Rotate Intermediate]       │
│ Backups   Daily to restic-garage · last 03:00 ✓                │
├ Use For ───────────────────────────────────────────────────────┤
│ Agent Certificates  [On]   Lifetime [30 days ▾]                │
│   Servers on step-ca  ████████████░░░  31 of 40                │
│   [Move One Server] [Move by Tag]                              │
│   Built-in authority  Active · 9 Servers · [Retire] (disabled) │
│ SSH Certificates    [On]   12 Servers set up · [SSH Logins ↗]  │
├────────────────────────────────────────────────────────────────┤
│ Recent events: renewed web-03 · revoked old-db (reported) …    │
└────────────────────────────────────────────────────────────────┘
States: Not Initialised → [Initialise] → Recovery Kit dialog (once)
        Unreachable → reason, last seen, fallback in use, link to the Stack
```

**Settings › HTTPS** (next to Agent Trust): an **Agent Certificates** card with the issuer (Built-in or step-ca), the trust anchors table (source, role, fingerprint, expiry, Servers using it, state), and the Retire and Distrust actions with step-up.

**Settings › Terminals:** an **SSH Logins** section with a rules table, New Rule, and the "Allow root" warning.

**Server page:**
- **Identity** card: issuer, short serial, expiry, last renewed, transport (mTLS), Revoke.
- **SSH** card:
  - Not Set Up: [Set Up SSH Certificates] opens a dialog with the command and waits live until the agent reports.
  - Host certificate valid until …
  - Renewal failed: reason.
  - [Remove SSH Certificates] (a task that removes the files and drop-in and reloads sshd).

**New Terminal dialog:** Type [Host Shell | SSH Login | Container]; for SSH Login, Login [deploy ▾] lists only the logins the user is allowed.

## 11. Audit (no keys or tokens are ever logged; certificates are public, but keys never leave memory)

| Action | When |
|---|---|
| `addon.stepca.init`, `addon.stepca.configure` | Initialise; Use For switches, lifetime |
| `agent.trust.anchor.add`, `.retire`, `.distrust`, `.reactivate` | Anchor changes (step-up) |
| `agent.certificate.fallback` | Built-in authority used because step-ca was down |
| `agent.certificate.revoke.report` | A revoke reported to step-ca, or still queued |
| `ssh.host.setup`, `ssh.host.remove`, `ssh.host.renew.failed` | Host certificate lifecycle |
| `ssh.login.rule.create`, `.update`, `.delete` | SSH Login rules |
| `ssh.user.certificate` | Every SSH Login: user, Server, login, KeyID, serial, validity |
| `terminal.open` (existing) | Gains `type: ssh-login` and the login |

Routine renewals are not audited one by one; they show in the Server's Identity card and in a counter. step-ca's own logs go to Service logs.

## 12. Build plan (after approval)

- **Phase A: add-on and agent certificates.**
  - `addons/catalog/step-ca` (pinned image, compose, `lifecycle`).
  - `addons/stepca.go`: init through the Admin API, fingerprint over the agent, provisioners, status, Rotate Intermediate.
  - `internal/stepca`: a client (OTT signing, sign, revoke, health) and a `stepcatest` fake.
  - `agents`: anchors table, pools, issuer switch, replica gate, fallback, `RenewBy`, revoke reports.
  - Routes, spec and clients; the add-on page and the Settings card; alerts; docs (`docs/ADDONS.md`, `docs/design/step-ca.md`).
- **Phase B: SSH.**
  - `install.sh --ssh-certificates` and its drop-in.
  - Agent task `ssh.host` and terminal mode `tcp` (loopback only).
  - The Core SSH client terminal, SSH Login rules, the Server SSH card and the New Terminal dialog.
- **Phase C (later, outline only):** Core's HTTPS and add-on TLS (OpenBao) from step-ca through ACME; SSH certificates for Actions; Get SSH Certificate; Teleport.
- **Tests:**
  - The `stepcatest` fake (Admin API, sign, SSH sign, revoke, health).
  - Agents: dual trust, the replica gate, an old-style agent (leaf only) passing mTLS with a step-ca certificate, fallback while active, 503 after retirement, Retire refused while built-in certificates exist, revoke reports queued.
  - Terminals: an end-to-end SSH Login against an in-process `x/crypto/ssh` server that trusts the fake's CA (principal refused, expired host certificate falls back to the pinned key).
  - Server tests for routes and audit; a web test of the add-on page and the dialog.
  - Each phase is checked with go vet, build and test plus the web build and unit tests.

## 13. Decisions (Kyle, 2026-11-01)

All the recommendations are approved:
1. Agent certificates stay at 30 days.
2. After the built-in authority is retired, a renewal while step-ca is down fails and raises an alert. There is no break-glass issuer.
3. Renewal after expiry is allowed within a grace period, for the latest serial of a non-revoked Server only, and is off by default.
4. Core is the SSH client, through a loopback-only tunnel in the agent.
5. Host setup is an explicit `install.sh --ssh-certificates`.
6. SSH Login rules map (user, group or role) to logins, scoped by Server tags, with root only when a rule names it.
7. Core reaches step-ca directly, with "Through the Server's agent" as an option.
8. A recovery kit is shown once at init.
9. Host Shell stays, with a per-Server Require SSH Login switch.
10. The built-in CA cliff gets a separate fix on main.

## 14. Questions for Kyle (answered above)

1. **Agent certificate lifetime:** keep **30 days** as the default (recommended, matches today), with 14 days available once all agents are new?
2. **After the built-in authority is retired:** if step-ca is down, should renewals simply fail and alert (recommended; Servers have at least 7 days of margin), or should the built-in authority stay as a dormant **break-glass** issuer, used only when a certificate would otherwise expire within 3 days?
3. **Long-offline Servers:** today a Server whose certificate expired must re-enrol. Should Core allow **renewal after expiry** within a grace period (for example 90 days), for the latest serial of a non-revoked Server only? I recommend yes, off by default.
4. **Who is the SSH client:** Core end-to-end through a loopback-only byte tunnel in the agent (recommended: the key never leaves Core), or the agent as the client with the key sent in the sealed task?
5. **Host setup:** an explicit `install.sh --ssh-certificates` run by the admin (recommended), or should the agent be able to set up sshd itself when started with a new option?
6. **SSH Login rules:** (user, group or role) → logins, scoped by Server tags, with root only when named explicitly. Is that the right model, and should root also require step-up?
7. **Reaching step-ca:** a direct address (recommended), with "Through the Server's agent" as an option?
8. **Recovery kit:** show the step-ca password and root fingerprint once at init for download (recommended), or keep them only inside Core?
9. **Host Shell:** keep it next to SSH Login, with a per-Server **Require SSH Login** switch (recommended), or remove Host Shell wherever SSH Login is set up?
10. **The built-in CA cliff (§1):** may I offer a separate small fix on main (two-step rotation of the built-in agent CA) for installs that will never use step-ca?
