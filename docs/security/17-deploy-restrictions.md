# 17. Deploy restrictions, Helm installs and the Kubernetes proxy

Fixes from the security review of 2026-11-14 (H-6, H-7, H-8, H-9, M-14, M-16, I-3, I-4).
Each section names what changed, what users or integrators will notice, and the tests.

## Docker security restrictions (H-6)

`internal/modules/environments/security.go`. With the restrictions on, these were accepted and gave
another container's mounts (the agent's Docker socket, Core's data) or host files. They are now refused:

| Restriction | Compose | Engine API (`CheckContainer`, `CheckService`) |
|---|---|---|
| Deny bind mounts | `volumes_from` (services and `container:`) | `HostConfig.VolumesFrom` |
| Deny bind mounts | top-level volumes that are `external` (both forms) or named anything other than `<project>_<key>` | — |
| Deny bind mounts | volume `driver_opts` with `o=bind`/`rbind` or `type=none` plus a device (already refused), `type: npipe` | `Mounts` of type `npipe`, and `volume` mounts whose `VolumeOptions.DriverConfig.Options` bind a host path |
| Deny bind mounts | `build.additional_contexts` read from disk (paths, `oci-layout://`); a `dockerfile` that is absolute, home-relative or goes through `..`; `build.ssh` | — |
| Deny host namespaces | `pid`, `ipc`, `network_mode` of `container:<x>` or `service:<x>`; `cgroup: host`; a top-level network named `host` | `PidMode`, `IpcMode`, `NetworkMode` of `container:<x>`; `CgroupnsMode: host` |

- Local build contexts were already refused under Deny bind mounts, so a build context outside the stack is
  covered. Contexts from images (`docker-image://`), other services (`service:`) and Git or HTTP URLs stay allowed.
- `CheckComposeProject(env, project, …)` knows the project's (or Swarm stack's) name, so the project's own
  volumes, which Compose names `<project>_<key>`, pass. Stack and Swarm callers use it. `CheckCompose`
  without a project refuses every explicitly named volume.
- Errors name what was refused: "volumes from other containers", "volumes outside the project (external or
  named)", "other containers' namespaces".

Tests: `TestSecuritySharing` (every row above, plus the allowed forms), and the existing
`TestSecurityContainer`, `TestSecurityCompose` and `TestSecurityComposeHostFiles`.

## The restriction check sees what Compose resolves (H-7)

Core expanded variables itself: `${A}` inside an env-file value stayed literal, and a Git Stack's additional
env files were never read. `ROOT=${A}` with `A=/` and `- ${ROOT}:/host` therefore passed the check while
Compose mounted `/`.

- `stacks.execute` now runs `docker compose … config --format json` before a `deploy` or `create` on a
  restricted environment. It uses the same `--file` and `--env-file` arguments, environment and directory
  as the run, and checks the result with `Security.CheckResolved`. That covers every env file Compose reads
  (the stack's, a Git Stack's additional env files and its `.env`), nested `${}`, includes and extends.
- It fails closed. If Compose can't render the configuration, nothing runs and the error says why.
- Core's own file check still runs first, also for `create`, and still catches what Compose would merge away
  (`include`, `extends`, `env_file`).
- Agents get the restrictions with the task, so the check runs where Compose runs:
  - `ExecutionOptions.Security` for Compose and Git Stack tasks.
  - `agentprotocol.ComposeTree.Security` for repository files.
  - A restricted deploy to an agent always uses the versioned Compose task.
  - The restrictions in a task are added to the environment's (`Security.Union`) and never lift them.
- Known limit: an agent older than this change ignores the field. For those agents only Core's file check
  applies until the agent is upgraded.

Tests: `TestRestrictionsCheckResolvedModel` (the nested-variable case is refused from the resolved model; an
agent's task restrictions apply; a render failure refuses; a clean model deploys; no render without
restrictions) and `TestRestrictionsForAgents`.

## Helm installs what was checked (H-8)

`internal/modules/kubernetes/helm.go`, `deploy`. The policy check rendered with `helm template` (no
cluster). The install fetched the chart again and rendered it with the connection's credentials, where
`lookup`, `.Capabilities` and a newer Git commit could change the objects.

- The chart is fetched once (one Git commit) and rendered once. That render is authorized and checked, and
  its objects, minus hooks and the chart's `crds/` CRDs, are what Helm installs.
- Helm runs Core's own binary as its post-renderer: `helm-post-render <file>`, set up in `cmd/server`. The
  post-renderer discards Helm's install-time render and prints the checked manifest. Lookups at install time
  therefore cannot add objects or copy Secrets into them.
- Where the cluster keeps role bindings, Helm runs as the person: `--kube-as-user wemanageit:<name>` and
  `--kube-as-group` for their groups, as the API proxy does. The cluster therefore authorizes hooks,
  lookups and the release Secret.
- Without role bindings, people who are not cluster administrators install with `--no-hooks`. A chart whose
  checked render has hooks is refused (409), with a message asking for role bindings or a cluster
  administrator.
- `installRelease` and the follow/enforce worker both use `deploy`. Check errors keep their codes (403, 409).
  The preview still uses `helm template`.
- `Module.PostRenderer` overrides the post-renderer program (tests).

Tests: `TestInstalledManifest`, `TestPostRender`, and in `TestKubernetesHelm` a Git chart with an object that
the stand-in helm renders only at install. That object is not installed, and the chart is fetched once. The
stand-in helm (`kubefake`) now runs `--post-renderer`.

## Kubernetes API proxy (H-9)

`internal/modules/kubernetes/proxy.go`.

- Non-WebSocket proxy requests need an API key (`Authorization: Bearer`). A browser session gets 403.
  Core's web app never calls the proxy: it only shows a kubeconfig, and the browser kubectl shell calls the
  proxy from Core. WebSockets opened with the session keep the existing Origin check.
- Every proxied response:
  - Loses `Set-Cookie`, `Set-Cookie2`, `Service-Worker-Allowed`, `Clear-Site-Data`, `Refresh`, `Link`,
    upstream `Content-Security-Policy*` and `Access-Control-Allow-*`.
  - Gets `Content-Security-Policy: sandbox; default-src 'none'`, `X-Content-Type-Options: nosniff` and
    `Cross-Origin-Resource-Policy: same-origin`.
  - Gets `Content-Disposition: attachment` unless it is JSON, YAML, Kubernetes protobuf, plain text or
    octet-stream.

Tests: `TestSecureProxyResponse`, and in `TestKubernetesKubectl` a session read of a service proxy path
gets 403.

## Prometheus address (M-14)

`internal/modules/kubernetes/metrics.go`.

- An address saved without a token keeps the stored token only when the host is the same
  (`platform.SameHost`). A new host gets no token.
- Queries dial through `probe.GuardedDialer`:
  - Cloud metadata is always refused.
  - Private addresses are refused while someone other than an instance administrator saves the address.
- Redirects are not followed.
- What people notice: cluster administrators who aren't instance administrators can no longer point a
  cluster at a private-network Prometheus. An instance administrator has to save it.

Tests: in `TestKubernetesMetrics`, a new address doesn't receive the stored token and no token is kept,
and the metadata address is refused.

## CSRF on signed-in routes and forms (M-16)

`internal/modules/routes/serve.go`, `gate` → `sessionRequest`. This applies to routes with `auth: user`,
on `/r/…` and `POST /form/…`.

- A request with the session cookie must carry `X-WMI-Request: 1` (Core's form page sends it). Otherwise
  the browser's fetch metadata must show one of these:
  - a same-origin navigation or script request (`Sec-Fetch-Site: same-origin` with `Sec-Fetch-Dest`
    `document` or `empty`);
  - a navigation the person started (`none` + `document`).
- A cross-origin or `null` `Origin` is refused.
- An image, frame or other subresource on Core's pages (a dashboard Text panel's `<img>`) is refused, and
  so is a form from a sibling subdomain (`same-site`).
- API keys, and requests without a session (which sign-in then decides), are not affected. Public routes
  (no auth, token, signature) are unchanged.
- Known limit: browsers that send no fetch metadata need the header for signed-in routes.

Tests: `TestSessionRequest`.

## Information findings (I-3, I-4)

- **Image builds** (`internal/imagebuild/imagebuild.go`):
  - `--build-context`, `--cache-to`, `--cache-from`, `--ssh` and `--allow` are reserved.
  - One-dash flags that contain `o`, `t` or `f` (`-otype=local,dest=/`, `-qo`, `-fx`) are refused; use
    long forms. Builds were already admin-only.
- **kubectl shell:** `--kuberc` is refused with the other file flags.

Tests: `TestFailuresAndValidation` cases, and the `TestKubernetesKubectl` refused-flag list.

## Follow-ups

- Engine API container creates can still name any existing volume in `Binds`/`Mounts`, including Core's
  (`wemanageit_app-data`). Refusing volumes that belong to another Compose project needs a label lookup
  on the engine at create time.
- A Compose service can join an external network (for example Core's), and a stack named like another
  Compose project shares its volume names. Neither gives host files, but both cross project boundaries.
- Helm on clusters without role bindings still runs lookups with the connection's credentials at install
  time. The post-renderer discards their output for regular objects, and hooks are refused or skipped for
  non-administrators, but turning on role bindings is the real boundary.
- Agents older than this change don't check the resolved Compose model (see H-7).
