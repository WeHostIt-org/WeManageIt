# Security 18: agent trust

This workstream fixes the Core ↔ agent findings of the 2026-11-14 security review: M-8 to M-12, M-15, L-8 to L-11, and the Info items I-7 and I-10. It builds on [12](12-agents-transport.md) (signed tasks, pinned authority). Each section says what changed, what an administrator has to do, and what is left.

## Artifacts are checked before use (M-8)

**Finding:** an artifact's SHA-256 was compared only when the download reached EOF. Tar readers stop at the end-of-archive marker and never read the padding after it, so for checkouts and builds the digest was never compared. A changed archive ran its on-pull script or build as root.

**Now:**
- The agent saves the whole artifact to a private temporary file and hashes it, then compares it with the digest in the signed task. Only then does anything read it.
- A mismatch, or a truncated download, fails the task before anything is extracted.
- The file is removed when the task closes it.
- This applies to every artifact (checkouts, builds, Compose projects, volume archives, host writes, upgrades).
- A signed task with an artifact but no signed digest is refused.

## Signed trust answers (M-9)

**Finding:** the hourly `trust` answer, and renewal answers, were protected only by TLS. In `both` or `public` trust mode, anyone with a publicly trusted certificate for Core's name could answer once with their own authority. The agent then pinned it in `identity.json` for good. Agents without a task key would also pin the interceptor's key.

**Now:**
- **Signing:** Core signs `trust` and `renew` answers with the task key, as `agentprotocol.TrustMessage` (`wmi-trust/1`). The signature covers:
  - the agent's ID;
  - the request's nonce (`X-WMI-Nonce`), so an answer cannot be replayed to another request;
  - the certificate, Core's authority, the task key, the trust mode and `RenewBy`.

  The signature is in the new `Identity.Signature` field.
- **Agents with a pinned task key** take a new authority, trust mode or renewal request only from a correctly signed answer. Otherwise they keep what they trust and log why. From a renewal they still take the new certificate: it must match their new key, and Core checks it on every request.
- **Agents without a task key** (enrolled with a Core from before Security 12) take an answer, including a task key, only over a connection whose certificate verifies against the authority they already pinned. With no private authority pinned (public trust only), there is nothing stronger to check than at enrolment, and the answer is taken as before.
- **Compatibility:**
  - Older agents ignore the new field.
  - An older Core does not sign. New agents with a key then keep their current authority and mode until Core is upgraded. Upgrade Core before rotating its authority.

## No unsigned window after enrolment (M-10)

**Finding:** a newly enrolled agent had the task key but accepted unsigned tasks until it first saw a signed one. Before an administrator approved the server, that could be days.

**Now:**
- An agent requires signatures from the moment a task key is stored, at enrolment or later.
- Only identities with no key accept unsigned tasks. These are agents enrolled with a Core from before task keys, which is the "verify-if-present" phase of [12](12-agents-transport.md#signed-tasks).
- `-require-signed-tasks` refuses those too.
- `SignedTasks` in `identity.json` is still written. It no longer changes anything for an agent with a key.
- **Rolling back:** rolling Core back to a version that does not sign stops work on every agent with a key. Upgrade Core again.

## Replay protection survives restarts (L-8)

- The IDs of accepted tasks are written, with their deadlines, to `seen-tasks.json` next to the identity (mode 0600, atomic replace).
- They are kept until the deadline, at most about a day, and the file holds at most 20,000 IDs.
- A captured signed task can no longer be replayed after the agent restarts.

## Log rotation checks every reopen (M-11)

**Finding:** after a followed log was replaced, the agent reopened the path without the symlink check. A local user who could write in a followed directory could swap the log for a link to `/etc/shadow` or the agent's key, and the root agent shipped it to Core.

**Now:** every open, the first and each one after rotation, checks:
- that the path and where its links lead are allowed;
- that the file opened is the one the links lead to after opening, so no swap can happen in between;
- that it is a regular file with no other hard links.

## Log paths: an allowlist (M-15)

**Finding:** a server's writers chose the log `allowPaths` themselves, and only a denylist applied. It missed `/var/lib/docker/containers/*/config.v2.json` (every container's environment) and `/root`.

**Now:**
- **Default:** a server with no allowed paths may read `/var/log` (`AgentConfigFor` sends it).
- **Writers:** a server's writers may allow paths under `/var/log` only. Any other path needs an administrator (403). Paths an administrator allowed earlier may stay when a writer saves.
- **Never readable**, by anyone, on Core and on the agent (whatever an older Core sends):
  - `/root`;
  - `/var/lib/docker/containers`, `/etc/docker` and `~/.docker`;
  - `/run/secrets`;
  - the agent's state (`/var/lib/wemanageit-agent`, `/etc/wemanageit`);
  - the earlier list.

  Container logs come from the containers source.
- **Migration:** settings saved earlier keep their paths, including ones outside `/var/log`, except the newly forbidden ones, which the agent refuses. Review **Observe → Ingestion → Agents**.

## Agent options and Core (M-12)

**Finding:** agent options switch features on and off. They do not contain a compromised Core: the `docker` task forwards any Docker API call, so a privileged container with `/` mounted is root with `-terminal` off. `-tunnel` reached any loopback port.

**Now:**
- **Documented:** [AGENT-SETUP.md](../AGENT-SETUP.md#what-the-agents-options-do-and-do-not-protect) and [TERMINALS.md](../TERMINALS.md) now say this plainly: whoever controls Core is root on every Docker server it manages.
- **`-docker-restricted`** (`WMI_DOCKER_RESTRICTED=true`, off by default) makes the agent refuse, whatever Core sends:
  - containers, Swarm services and Compose definitions with host paths, privileged mode, host namespaces, devices, added capabilities, security options or sysctls. These are Environment Security's checks (`environments.Security`), run by the agent itself;
  - privileged execs;
  - execs, terminals, archive uploads and other changes in the agent's own container;
  - Docker plugins;
  - Git Stacks, Compose projects from repositories and image builds, whose files arrive in an archive the agent does not check.
- **`-tunnel-ports`** (`WMI_TUNNEL_PORTS`, comma-separated) limits tunnels to the listed loopback ports, such as 22 and a step-ca add-on's port. Empty allows any, as before.
- **Why off by default:** turning restrictions on would break existing servers whose containers use bind mounts or host networking. An administrator who wants the boundary sets both options. The installer keeps them through `--update-options`.

## Agent transport limits (L-9)

- **Headers before bodies:** a signed agent request's headers are checked before Core reads its body: time window, nonce, Ed25519 certificate, and chain to the agent authority. A request that fails gets 401 without its body being read. This also applies to `/agent/v1/uptime/…`.
- **Check-ins:** at most 6 a minute per agent (429 with `Retry-After`).
- **Long polls:** at most 8 open per agent (429).
- **Large bodies:** at most 32 check-in or telemetry bodies are read at once, across all agents (503 with `Retry-After`). Agents retry.

## Installer (L-10)

- `install.sh --method docker` wrote `""-core=…` (invalid YAML), and its values went through `printf` as the format, so `%` and `\n` were interpreted (YAML injection).
- `yaml()` now passes values as data, drops control characters, and quotes them.
- A test runs the function and parses its output.

## Registry update checks (L-11)

- Image names come from an agent's container list. For a host not configured under **Registries**, Core now connects only through the probe guard: no loopback, private, link-local or metadata addresses.
- Errors for such hosts say only `Cannot reach <host>`, with no port or address oracle.
- No registry client follows a redirect to another scheme or host.
- Configured registries are reached as configured, private addresses included.

## Info items

- **I-7:** enrolment refuses server names with control or bidirectional characters (`printable`, as for keys).
- **I-10:** on Alpine and SUSE, package tasks act only on installed packages and never downgrade:
  - they first run `apk info -e` or `rpm -q`;
  - they ask for `name>=version`;
  - `zypper` no longer gets `--oldpackage`.

## API changes

- **Agent protocol:**
  - `Identity.Signature` is new on `trust` and `renew` answers.
  - Agent requests can now get 429 (`checkin`, `poll`) and 503 (`checkin`, `telemetry`).
- **`PUT /api/observe/agent-logs/{environmentId}`:** answers 403 when a non-administrator allows a path outside `/var/log`. More paths are now refused with 400.
- **Agent options:** `-docker-restricted` (`WMI_DOCKER_RESTRICTED`) and `-tunnel-ports` (`WMI_TUNNEL_PORTS`) are new.

No REST request or response shapes changed, so `docs/openapi.json` and the clients are unchanged.

## Not done here

- **`-docker-restricted` by default:** a later release could make the restricted policy the default for new installs (an installer option), once Core shows which servers would be affected.
- **Host writes with `-os-updates`:** `ProtectSystem=false` still lets a host write become root code execution. The documentation says so. Refusing writes to the agent's own state and to systemd and cron directories is a possible follow-up.
- **Compose files inside archives:** Git Stacks and repository projects are refused under `-docker-restricted` rather than checked. Checking their files after extraction would let them run there.

I-8 was done later; see the follow-up below.

## Follow-up 2026-11-17: release signature in `install.sh` (I-8)

**What was wrong.** `install.sh` checked the agent it downloaded against `SHA256SUMS`, which came from the same Core over the same connection. A compromised Core, or anyone who could change what it serves, could serve another agent with a checksum to match. The release job already signs a manifest naming each agent binary's SHA-256 ([04](04-release-integrity.md)), and agents check it before they upgrade themselves. The installer did not.

**What changed.**

- **Core serves its release's manifest** next to the binaries:
  - `GET /agent/v1/download/manifest.json` is the JSON the release job signed;
  - `GET /agent/v1/download/manifest.sig` is its signature, base64, as `cosign sign-blob` writes it.

  Core serves only a manifest that verifies with its release key and names its own version. It looks in three places, in order:
  1. the newest release from the last release check;
  2. the copy it kept (`version_settings.own_manifest`, new);
  3. its own release, fetched by tag from a GitLab or GitHub feed. Because the route is public, Core tries this at most once every ten minutes after a failure.

  Development builds answer 404 and say why.
- **The installer checks the signature.** Its key is `internal/releasekey/release-signing.pub`, written into `install.sh`, so it does not arrive with the download it checks. This follows the agents' own upgrade check, which uses the key the agent carries, never one sent with the release. The installer:
  1. verifies the signature with `openssl`: `dgst -sha256 -verify` for ECDSA P-256, the release key's type, and `pkeyutl -rawin` for Ed25519, the other type `releasekey` accepts (OpenSSL 3.0 or later);
  2. requires the agent's SHA-256 to be the one the manifest gives for the platform.

  This covers the system service, `--upgrade` and `--method recovery`. `SHA256SUMS` is used only with the opt-out below.
- **Where the key comes from.**
  - Core serves the script unchanged, so it is the repository's `install.sh` at Core's version.
  - A fork that sets `WMI_RELEASE_PUBLIC_KEY` on Core gets that key written into the script it serves.
  - `--release-key FILE` names a key on the command line.
- **The installer fails closed.** When the signature cannot be checked at all, the installer stops and installs nothing. That happens when `openssl` is missing (or too old for an Ed25519 key), when Core is a development build, or when Core has no manifest for its release.
  - `--insecure-skip-signature` falls back to Core's `SHA256SUMS`, with a warning, as before this change. The name follows the existing `--insecure-skip-checksum`, which still installs whatever the checks say and now implies it.
  - A signature that does not verify, or an agent the verified manifest does not name, is refused even with `--insecure-skip-signature`.
- **No fallback to the agent's own check.** The finding suggested running the downloaded agent to check its release when `openssl` is missing. That is circular: the binary under test would decide whether it is genuine, and a forged one would say yes. The installer refuses instead.
- **Tests:**
  - `TestInstallReleaseSignature` runs the script against a fake Core with real `openssl`. It covers a genuine release, a manifest signed with another key, a manifest changed after signing, the built-in key, a platform the manifest does not name, and an unsigned Core with and without the opt-out. With OpenSSL 3 it also checks an Ed25519 key; with older versions, that such a key is refused as unverifiable.
  - `TestInstallUpgrade` now runs against a signed release.
  - `TestInstallScriptReleaseKey` checks that the script's key matches `internal/releasekey`, and the fork override.
  - `TestInstallScriptAndBinaries` covers the two new downloads.
  - `TestOwnRelease` and `TestTagFeed` cover how Core finds its manifest.

**What users notice.**

- After the download, install commands print *The agent matches the signed release X*.
- A server without `openssl` stops with a message that names it. Install `openssl`, or pass `--insecure-skip-signature`.
- On a development build of Core, systemd and recovery installs need `--insecure-skip-signature`.
- A released Core whose feed is neither GitLab nor GitHub is in the same position while a newer release than its own is the newest. Check for releases while Core runs the newest release, or use the opt-out.
- `--method docker` is unchanged: it pulls the agent image by tag, as before.
- No REST request or response shape changed, so `docs/openapi.json` and the clients are unchanged.

**Known limits.**

- **The script still comes from Core.** A compromised Core can serve an `install.sh` with another key or no check at all. This change stops a genuine script from being given a forged agent, from Core's agent directory, a volume, a proxy or the connection. An installer taken from the repository at Core's release tag, and compared with what Core serves, does not depend on Core at all; [AGENT-SETUP.md](../AGENT-SETUP.md#release-signature-check) explains how.
- **No downgrade protection.** A compromised Core can serve an older genuine release with its manifest, and the installer accepts it.
- **Key rotation** needs a new script, just as it needs new agents.
- **Native agent upgrades** still read only the newest release's manifest, not the copy kept here.
- **Not tested here:** a release signed in CI. Test keys stand in for it, and the manifest has the form `scripts/release-sign.sh` writes. The script ran with OpenSSL 1.1.1, so only the ECDSA path, the one the release key uses, was verified end to end.
