# 4. Release integrity, CI and image hardening

Audit findings **H7** (self-upgrade trusts the registry), **H8** (CI can publish images from
any branch), and the hardening items on non-root images, digest pinning and agent package
checksums.

## What changed

### Signed releases, verified upgrades (H7)

- **Signing in the release job.** After pushing the images, the release job runs
  `scripts/release-sign.sh`. It takes the digest of each multi-platform index
  (`server` and `agent`) that `scripts/release-check-index.sh` checked against the digests
  the build reported, not what the tag points to (L-20,
  [21](21-secrets-ssrf-deps.md#release-path-follow-up-2026-11-17)). It signs both indexes in the registry with cosign, using a key and
  without the public transparency log. It reads the checksums of the agent binaries the
  server image serves (`/app/agents/SHA256SUMS`, built once for every platform). It then
  writes a manifest:

  ```json
  {"version":"1.4.0","images":{"server":{"repository":"…/server","digest":"sha256:…"},"agent":{…}},
   "binaries":{"linux-amd64":"sha256:…","linux-arm64":"sha256:…","linux-arm":"sha256:…"},
   "desktop":{"version":"0.1.0","files":{"windows-x86_64-msi":{"name":"…","url":"https://…","sha256":"…"},…}}}
  ```

  The `desktop` section comes from `scripts/release-desktop.sh`, which runs just before
  signing. It uploads each WeManageIt Desktop installer from the desktop jobs to the
  project's generic package registry, under the release version. It then writes the app's
  own version, and each installer's name, address and SHA-256, under the platform key the
  app uses (`windows-x86_64-msi`, `linux-x86_64-appimage`, `linux-aarch64-appimage`). Core
  passes the section and the files on to signed-in apps (`GET /api/desktop/release`). The
  app checks the signature and each file's SHA-256 itself. A release with no installers
  has no `desktop` section.

  The standalone apps' images ([Editions](../EDITIONS.md)), `wemonitorit`, `weobserveit`, `wesecureit` and `werecoverit`, are
  signed the same way and named in the same manifest under their image name
  (`"wemonitorit":{"repository":"…/wemonitorit","digest":"sha256:…"}`). The release job
  lists them in `release/edition-images.txt`, one checked index per line. A standalone
  app's in-app upgrade installs only the digest under its own name.

  It signs the manifest with the same key (`cosign sign-blob`) and appends the digests, the
  manifest and its signature to the release notes. The manifest and signature go in two
  HTML comments, `wemanageit-release-manifest:` and `wemanageit-release-signature:`, both
  base64. The job fails, and publishes no release, when the key is missing or does not
  match the public key committed in the repository.
- **Core keeps the manifest.** The release check reads the manifest from the release's
  `description` (GitLab) or `body` (GitHub) and stores it in `version_settings`, in two new
  columns: `manifest` and `manifest_signature`.
- **Upgrades check the signature first.** Before an in-app upgrade, Core verifies the
  manifest against the release public key. It also requires the manifest's version to be
  the release being installed: the newest release for Core, and Core's own version for
  agents. Then, for Core and for each agent:
  - it pulls `<the running image's repository>@<signed digest>`, by digest, never by tag;
  - it requires the pulled image's `RepoDigests` to contain that digest;
  - it requires the image's `org.opencontainers.image.version` label to equal the signed
    version. A missing or unparseable label now **refuses** the upgrade; before, the check
    was skipped;
  - it tags the verified image as the reference the container runs (for example `:latest`).
    The helper then recreates the container from the image that was checked, and the
    container stays on `:latest` for later upgrades.

  Releases without a signed manifest (every release before this change), a bad signature,
  or a build without a key are refused with a message. You then upgrade where Core is
  deployed, as before.
- **Native agents check the release themselves.** An agent that runs as the system service
  upgrades to the binary Core sends only when the manifest verifies against the release key
  **built into the agent** (`internal/releasekey`, the same key and the same
  `WMI_RELEASE_PUBLIC_KEY` override), names a newer version, and gives the binary's SHA-256
  for the agent's platform. Core checks the same before sending, so a compromised or
  misconfigured Core cannot make agents install anything but a genuine release. Releases
  whose manifest lists no binaries (1.21.4 and earlier) are refused; such agents upgrade
  once with `install.sh --upgrade`. See [UPGRADES.md](../UPGRADES.md#native-agents).
- **The key.** The public key is built in from `internal/releasekey/release-signing.pub`.
  An operator can override it with `WMI_RELEASE_PUBLIC_KEY` (PEM), for example for a fork
  that publishes its own releases. ECDSA P-256 (cosign's default) and Ed25519 keys are
  accepted.
- **Mirrors work.** Core pulls by digest from the repository the container already runs.
  A mirror of the release images therefore works: the signature covers the digest, not
  the registry name.
- **Agent binaries.** The Core image builds `SHA256SUMS` next to the agent binaries in
  `/app/agents`, so the image signature covers both. Core serves the file at
  `/agent/v1/download/SHA256SUMS`. Since 2026-11-17, `install.sh` instead checks the
  downloaded agent against the signed manifest of Core's release
  (`/agent/v1/download/manifest.json` and `manifest.sig`) with the release key it
  carries, and uses `SHA256SUMS` only with `--insecure-skip-signature`. See
  [18, I-8](18-agent-trust.md#follow-up-2026-11-17-release-signature-in-installsh-i-8).

Verifying an image by hand:

```bash
cosign verify --key internal/releasekey/release-signing.pub --insecure-ignore-tlog=true \
  registry.wehostit.org/wehostit_staff/wemanageit/server@sha256:<digest from the release notes>
```

### CI (H8)

- `npm ci --ignore-scripts` everywhere: the web build, the TypeScript client and the image's
  web stage. No dependency install script runs. esbuild, the only package that needs its
  binary, finds it through its platform package without its install script.
- **Release job:**
  - runs only when `$CI_COMMIT_REF_PROTECTED == "true"` on the default branch;
  - uses `environment: release`, so `RELEASE_TOKEN` and the signing key can be scoped
    to it;
  - saves `release/manifest.json` and `release/manifest.sig` as artifacts.
- **Images job** (privileged Docker-in-Docker): runs automatically on protected branches
  only. On other branches it is a manual job that is allowed to fail.
- `docker:28`, `docker:28-dind` and `tonistiigi/binfmt` are pinned by digest.
- **New jobs** (both allowed to fail until the current findings are triaged):
  - `govulncheck`: govulncheck v1.8.0 over `./...`;
  - `npm-audit`: `npm audit --omit=dev --audit-level=high` for `web` and
    `clients/typescript`, reading the lock files only.

Rules in `.gitlab-ci.yml` alone are not a boundary: a branch can change the file. The
GitLab settings below are what keeps a Developer, or a compromised dependency, from
publishing an image or a release.

### Images, Compose and Helm

- **Base images pinned by digest**, as multi-platform indexes, in `Dockerfile` and
  `Dockerfile.agent`: Alpine 3.24, docker 28 CLI, Go 1.26.12 and Node 24. Update the tag and
  the digest together. The CI images the release depends on, the BuildKit builder and the
  bundled database in the Compose files are pinned the same way; see
  [21](21-secrets-ssrf-deps.md#release-path-follow-up-2026-11-17) for how to refresh them.
- **Core no longer runs as root.** The image has a `wmi` user (uid and gid 10001), and
  `/data` belongs to it. The entrypoint (`/usr/local/bin/wmi-entrypoint`, under tini, from
  `scripts/wmi-entrypoint.sh`) depends on how the container starts:
  - **Started as root** (Compose, `docker run`, in-app upgrades), the entrypoint:
    1. hands `/data` to wmi once, if it still belongs to root from an older image;
    2. gives wmi a private copy of each secret file it cannot read (see below);
    3. adds wmi to the group of the mounted Docker or Podman socket, or of `DOCKER_GID`;
    4. switches to wmi with su-exec.
  - **Started as another user** (Kubernetes, `--user`), it runs Core directly.

  *Secret files.* A Compose file secret (`secrets: db_password: file: ./.secrets/db_password`
  in `compose.yaml`) is a bind mount that keeps the host file's owner and mode, usually root
  and 0600, which wmi cannot read. 1.19.0 then stopped with *Provide DATABASE_URL or a
  readable DATABASE_PASSWORD_FILE*. Now, for each variable that names a file Core or the
  `wmi` CLI reads (`DATABASE_PASSWORD_FILE`, or `/run/secrets/db_password` when neither it
  nor `DATABASE_URL` is set; `DATABASE_SSLROOTCERT`, `MASTER_KEY_FILE`, `TLS_CERT_FILE`,
  `TLS_KEY_FILE`, `WMI_CA_FILE` and `WMI_ENV_FILE`), the entrypoint checks as wmi whether
  the file is readable. If it is not, the entrypoint:
  - copies the file to `/dev/shm/wmi-secrets/<VARIABLE>` (a tmpfs, so the copy never reaches
    a disk; `/run/wmi-secrets` when `/dev/shm` is not a tmpfs). The directory is 0700 and the
    copy 0400, both owned by 10001;
  - points the variable at the copy;
  - logs one line naming the variable and the file, never the contents.

  The original is never chmod-ed or chown-ed: the `db` container reads the same file as the
  postgres user, and a read-only mount or a Docker secret cannot be changed anyway. A copy
  does not follow later changes to the original. Core otherwise reloads `TLS_CERT_FILE` and
  `TLS_KEY_FILE` when they change, so for those, make the files readable by 10001
  (`chown 10001:10001`, or a group and mode that let it read them) and no copy is made. When
  Core runs as another user from the start, the entrypoint cannot help. An unreadable
  password file then fails with an error that names the file and the fix: make it readable
  by Core's uid, set `WMI_RUN_AS_ROOT=true`, or provide `DATABASE_URL`.

  Core and everything it starts (git, deno, docker, helm, kubectl, trivy) run as wmi. Only
  tini, as PID 1, stays root. `WMI_RUN_AS_ROOT=true` keeps the old behaviour, for engines
  whose socket a group cannot open, such as a rootless socket owned by another user.

  *Why there is no `USER` line:* with `USER 10001`, every existing installation would break
  on upgrade. The `/data` volume belongs to root, and an in-app upgrade keeps the old
  container's settings, so Core could not write to it or reach Docker until someone fixed
  it by hand. The entrypoint gives the same result, a non-root Core, and migrates
  installations in place.
- **`compose.yaml`:**
  - `app`:
    - `cap_drop: [ALL]`, adding back only CHOWN, DAC_OVERRIDE, FOWNER, SETGID and SETUID,
      which the start script needs to hand over `/data`, read and copy root's secret files,
      and switch users. Core itself runs with no capabilities.
    - `DOCKER_GID` (optional) and `no-new-privileges`.
  - `db`: `no-new-privileges`.

  To start Core directly as wmi without the root start script, use:

  ```yaml
  user: "10001:10001"
  group_add: ["<gid of the docker group: getent group docker | cut -d: -f3>"]
  ```

  In that case `/data` and the secret files (`./.secrets/db_password`) must already be
  readable by 10001, for example with `chown 10001:10001 .secrets/db_password`. You can then
  drop `cap_add`.
- **`compose.agent.yaml`:** `no-new-privileges`. The agent stays root: it uses the Docker
  socket, and the host when asked. Dropping capabilities would break host management and
  OS updates.
- **Helm:**
  - **Core:**
    - `runAsNonRoot` with uid, gid and fsGroup 10001, and the `RuntimeDefault` seccomp
      profile;
    - all capabilities dropped, and no privilege escalation;
    - `readOnlyRootFilesystem` (`core.readOnlyRootFilesystem`, default true), with
      `emptyDir` volumes for `/tmp` and `/home/wmi`, where the tools keep their caches.
  - **Upgrading an existing release:** files Core wrote as root become group-owned by 10001
    through `fsGroup`, so Core can use them. This needs a volume type that supports
    `fsGroup`. On one that does not (some hostPath and NFS setups), run once as root:

    ```bash
    chown -R 10001:10001 /data
    ```

    You can do this from a debug pod, or from an init container with `runAsUser: 0`.
  - **Backup agent DaemonSet:**
    - runs as root to read every node file the policies back up, with all capabilities
      dropped except `DAC_READ_SEARCH`;
    - no privilege escalation, a read-only root filesystem with `/tmp` as an `emptyDir`
      (`HOME=/tmp` for restic's cache), and the `RuntimeDefault` seccomp profile.

### Process sandboxes in the container

The Core image ships bubblewrap (`bubblewrap~0.12.0`, Alpine 3.24's package, not setuid).
Three things use it:
- process-sandboxed Actions;
- isolated app builds;
- plugin handlers, which also switch to uid 65534 inside the sandbox.

Core runs as uid 10001, so bubblewrap must create an **unprivileged user namespace**, and
then mount `/proc`, `/dev` and `/tmp` inside it. A default Docker container stops this in
three places:

| Blocker | What it does | Compose (`security_opt`) | Kubernetes |
|---|---|---|---|
| Docker's default seccomp profile | allows `unshare` and `clone` with namespace flags only with CAP_SYS_ADMIN | `seccomp=unconfined`, or a profile that allows `unshare`, `clone`, `setns`, `mount`, `umount2` and `pivot_root` | `seccompProfile: {type: Unconfined}`, or a `Localhost` profile |
| The `docker-default` AppArmor profile | denies `mount` | `apparmor=unconfined` | `appArmorProfile: {type: Unconfined}` |
| Masked `/proc` paths | the kernel then refuses a new procfs mount | `systempaths=unconfined` | `procMount: Unmasked`, which needs `hostUsers: false` (user-namespaced pods) |

The host must also allow unprivileged user namespaces:
- `kernel.unprivileged_userns_clone=1` on older Debian kernels;
- `user.max_user_namespaces` > 0;
- on Ubuntu 23.10 and later, AppArmor's `kernel.apparmor_restrict_unprivileged_userns` lets
  only profiled programs create them. Under `apparmor=unconfined` the container's processes
  are unconfined and blocked, so either set it to 0 on the host, or load a profile for
  `/usr/bin/bwrap` that has the `userns` permission.

`compose.yaml` keeps all three loosened options **commented out**. Each one widens what
an escape from Core's own process could do, and the default trade-off is a confined
container. To use process sandboxes, uncomment them. The Helm chart sets none of these; set
them in your own values or patch, where the cluster supports it.

**When bubblewrap cannot run,** Core checks once, at the first use, by running bubblewrap
with the namespaces a sandbox uses. Then:
- the script isolation settings (`GET /api/actions/isolation`, shown with the Action
  sandbox fields) report *"Process sandboxes need user namespaces, which bubblewrap cannot
  create here (…)"*, with bubblewrap's own error;
- Actions that require a process sandbox fail with that message;
- app builds log *"Building without a process sandbox: …"* and go on;
- plugin handlers run without the OS sandbox, as `wmi` with Deno's permissions only.

Container sandboxes on a Docker server don't need any of this.

### Agent packages

`scripts/package-agents.sh` now keeps the expected SHA-256 of each restic 0.18.0 and
rclone 1.69.1 download in the script. It no longer trusts a `SHA256SUMS` fetched from
the same site as the files. To change a version, update the version and its checksums
together, from the project's signed `SHA256SUMS`. The `RESTIC_VERSION` and `RCLONE_VERSION`
overrides were removed.

## What you must do in GitLab

Do these **before** merging this change into `main`. The release job fails until the
signing key is set up.

1. **Create the signing key** (on a trusted machine, not a CI runner):

   ```bash
   cosign generate-key-pair
   ```

   Commit `cosign.pub` as `internal/releasekey/release-signing.pub`, replacing the
   placeholder text. Keep `cosign.key` and its password offline as well, for example in
   the team's password manager.
2. **Protected environment `release`:**
   1. Settings → CI/CD → Environments → create `release`.
   2. Operate → Environments → Protected environments: protect `release`, allow
      Maintainers to deploy, and optionally require an approval.
   3. Settings → CI/CD → Variables: add these variables, each scoped to the environment
      `release`, with *Protect variable* on:

      | Variable | Type | Value | Masked |
      |---|---|---|---|
      | `COSIGN_PRIVATE_KEY` | File, or a variable holding the PEM | contents of `cosign.key` | — |
      | `COSIGN_PASSWORD` | variable | the key's password | yes |
      | `RELEASE_TOKEN` (when set) | variable | moved here from project scope | — |
3. **Protected branches:** keep `main` protected, with Maintainers allowed to push and
   merge. The release job runs only when the default branch is protected, and `images` runs
   automatically only on protected branches. Protect `security/master` too if its images
   job should run without a click.
4. **Protected container tags** (Deploy → Container registry → Protected tags, or the
   project's container registry protection rules): protect the pattern `.*`. Do this for
   the `server` and `agent` repositories, or project-wide. Only Maintainers can then push
   or delete tags, which keeps a Developer's job token from overwriting `latest` or a
   version tag. Without it, a branch pipeline can still push with `CI_REGISTRY_PASSWORD`.
   In-app upgrades refuse an image whose digest isn't signed, but `docker compose pull`
   users would get it.
5. **Dedicated runner for privileged jobs:** register a project runner with privileged
   Docker that is not shared with other projects. Give it the tag `wmi-privileged` and set
   it to *Run untagged jobs: no* and *Protected: yes*. Protected runners only take jobs
   from protected branches. Then add `tags: [wmi-privileged]` to the `.docker` template in
   `.gitlab-ci.yml`. Don't add the tag before the runner exists, or the image and release
   jobs will wait for it forever.
6. **Triage the new scan jobs.** When `govulncheck` and `npm-audit` pass, remove their
   `allow_failure: true`.

The same advice applies to the plugins repository: keep `CATALOG_SIGNING_KEY` in a
protected environment used only by `publish`, and pin `denoland/deno` by digest.

## API and data changes

- No HTTP API change.
- Database:
  - `version_settings.manifest` and `version_settings.manifest_signature` (text,
    default `''`) are added on start.
  - New error messages (409) on `POST /api/versions/upgrade/core` and `/agents`, when a
    release is unsigned, the signature is wrong, or the build has no key.
- New public download: `GET /agent/v1/download/SHA256SUMS`.
- New environment variables:
  - Core container: `WMI_RELEASE_PUBLIC_KEY`, `WMI_RUN_AS_ROOT`, `DOCKER_GID` and
    `DOCKER_SOCKET`;
  - release job: `COSIGN_PRIVATE_KEY` and `COSIGN_PASSWORD`.
