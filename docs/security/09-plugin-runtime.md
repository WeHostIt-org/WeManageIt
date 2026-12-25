# 9. Plugin runtime hardening

Audit 2026-10-20, plugins section: Mediums M1, M5, M6, M7 and M8, Lows L1, L2 and L3, and the container panel finding.

## Hooks (API 3)

- **Key first.** A hook's address is now `POST /hooks/plugins/<plugin>/<hook>/<connection>/<key>`. Each connection has its own random key, kept sealed in `plugin_hook_keys`, and `ctx.hookUrl` returns the full address. WeManageIt checks the plugin, the hook, the connection and the key in constant time before Deno starts. An unknown plugin, hook or connection, a connection that isn't set up, or a wrong key all get the same `404`. The old address without a key also answers `404`.
- **Ordering and limits.** The body (up to 1 MiB) is read and the key checked before a slot is taken. Hooks and signed webhooks (API 4) now use separate pools of four slots each. Each address may make 60 hook requests a minute. The limiter tracks up to 10,000 addresses, and when it is full it forgets the oldest instead of refusing everyone.
- **Acts for nobody.** A hook run gets no acting user. That means no `wmip_` token, no `ctx.wmi`, no relayed or pinned hosts, and no `Authorization` header. The `secrets.*`, `identity.*`, `containers.*` and `backups.*` host functions are refused. A manifest can opt in for each hook, and these opt-ins are part of the reviewed manifest and of the update consent below:
  - `"authorization": true` passes the service's `Authorization` header to the handler;
  - `"host": ["secrets" | "identity" | "containers" | "backups"]` allows those groups (each except `secrets` also needs its entry in the manifest's `host`);
  - `"actAs": "installer"` runs the hook as the installing administrator, while they still are one.
- **Generic errors.** A handler's error goes to Core's log. The caller sees "The hook could not process this request" (400) or "The hook cannot take this request now" (503).

There is no plugin enable/disable switch yet. A connection that isn't set up (required fields missing) counts as disabled. Uninstalling a plugin removes its keys.

## Host functions by mode and caller

`invocation` now carries the handler's `Mode` and the `Hook`. Before the manifest's `host` list is checked:

- **Mutating functions** (`store.put/delete`, `secrets.put/delete`, `identity.grant/revoke`, `containers.*`, `backups.*`, `legacy.connection`):
  - refused when someone who is not an administrator calls the handler;
  - refused for a read handler that someone calls.
- **Functions that change Core or servers** (`identity.grant/revoke`, `containers.*`, `backups.*`, `legacy.connection`) are refused for every read handler, including background ones. Background read handlers (schedules, polls and Core's own plan reads, with no caller) keep `store` and `secrets` writes, so imports and plans still work.
- **Container panels** (`POST /api/environments/{id}/plugin-panels/{plugin}`):
  - now require a viewer, operator or administrator role;
  - accept up to 20 arguments, each a short scalar (`container` must look like a container name);
  - run with the caller's role, so a viewer's panel can't change anything;
  - hide the handler's logs from non-administrators.
- **`containers.deploy` and `containers.remove`** reach only:
  - servers named in the connection's agent fields;
  - the `environmentId` an administrator passed to a write or job handler;
  - servers an administrator chose for this connection before, kept in `plugin_environments`.

  Deploys are refused for:
  - privileged mode, `--cap-add`, `--security-opt`, `--device` and `--device-cgroup-rule`;
  - the host's (or another container's) pid, ipc, uts, userns, cgroup or network namespace;
  - bind mounts, except the exact folders an administrator chose for the connection on that server (`connection.folders`), and `/etc/localtime`, `/etc/timezone` and `/etc/ssl/certs` read-only. A chosen folder inside another that the plugin may write to does not count, because whoever writes there can replace it with a link. A folder that holds, is or is in the agent's folder for files with secrets is refused even then; the agent reports that folder at each poll and check-in.
- **`legacy.unseal`** opens only a sealed value that one of the plugin's own legacy tables holds.

## Egress

- Deno is given `host:port` for every host: the declared port, else 80 for an `http://` setup address, else 443. Core's own API host gets the same treatment.
- `--deny-net` always covers `0.0.0.0/8`, `169.254.0.0/16`, `100.100.100.200` and `[fd00:ec2::254]`. It also covers:
  - loopback (`127.0.0.0/8`, `[::1]`), unless an allowed host is itself loopback, such as Core's API at `127.0.0.1`;
  - RFC 1918 and CGNAT space, unless the connection's own setup names the host or an allowed host is a private address literal.
- Deno 2.9 checks `--deny-net` against resolved addresses, so DNS rebinding to a denied range fails. That was verified on Deno 2.9.7, where IPv4 ranges work but IPv6 ranges don't parse, so IPv6 is denied by address only.
- Core probes each Deno binary once. If the binary doesn't accept ranges, a handler that reaches hosts directly is refused with a message to update Deno.
  - **Deviation from the brief:** I did not build the relay fallback. Relayed requests need a `wmip` token, and a token needs an acting user, which schedules and hooks don't have. Failing closed seemed better than adding a token without a user.

## OS sandbox

Core probes once whether bubblewrap can run Deno.

- **With bubblewrap:** handlers run under the existing `internal/sandbox` process profile, plus `--unshare-user --uid 65534 --gid 65534`, with `--unshare-net` when the handler reaches no host. The bundle and Deno's directory are bound read-only, and the call directory and Deno cache read-write.
- **Without bubblewrap, when Core runs as root** (`WMI_RUN_AS_ROOT=true`; the default image now runs Core as the unprivileged `wmi` user, so there handlers run as `wmi` with only Deno's permissions unless bubblewrap works): handlers run as `nobody` (`SysProcAttr.Credential`) under `prlimit --nproc=1024` when prlimit exists. Bundles, the Deno cache and call directories then live under `/tmp/wemanageit-plugin-sandbox` (root-owned, mode 0711):
  - bundles are group-readable by nobody;
  - the cache and the call directory are nobody's.
- **Always:** `--v8-flags=--max-old-space-size=<MemoryMB>` (512 by default, `Module.MemoryMB`).
- **Not done here:**
  - cgroup limits: Core usually has no delegated cgroup, so use the container's or the pod's limits;
  - letting bubblewrap run in the container: the image ships it, but Docker's default confinement blocks the user namespaces it needs. See "Process sandboxes in the container" in [04-release-integrity.md](04-release-integrity.md).

## Identity and namespace

- **Official namespace.** IDs starting with `wemanageit.` install only from the official catalog. Upload, install and the install Execution all check this, and the check needs no index, so it holds when the official index isn't loaded. An ID installed from the official catalog can't be taken over by another source either.
- **Source is part of a plugin's identity** (all uploads count as one source). Installing from another source answers `409 {"replaceSource": true, "installedFrom"}` until the request sets `replaceSource`. The install then wipes the old plugin's state in the same transaction: store, secrets, connections (named and single), event sources and events, schedule runs, tokens, hook keys and server bindings.

## Sensitive operations and consent

- **Denied.** Plugins may never be granted `/api/plugins*`, `/api/marketplace*`, `/api/plugin-runtime*`, `/api/versions*`, `/api/settings*`, `/api/registries*`, `/api/actions/isolation`, `/api/backup-downloads*`, or any path ending in `/download`. `VerifyToken` also checks this on each request.
- **Consent.** `pluginkit.Manifest.Grants()` lists what a plugin may do: `operation:`, `host:`, `egress:`, `hook:` and each hook opt-in. An update whose manifest adds a grant answers `409 {"grants": [...]}` unless the request lists those grants in `grants`. The Marketplace review sends the grants it showed. `wmi plugin install --yes` sends all of them and now prints them first. Uploads return `grants`.

## API changes (for regeneration on security/master)

- `InstallInput` (`POST /api/plugins/install`): new `grants: string[]` and `replaceSource: boolean`, plus new 409 bodies carrying `grants` or `replaceSource`/`installedFrom`.
- `Upload` (`POST /api/plugins/uploads`): new `grants: string[]`.
- The public hook route is now `POST /hooks/plugins/{plugin}/{hook}/{conn}/{key}`.
- Manifest `hooks[]`: new `authorization`, `host` and `actAs`.

## Follow-ups

- **Plugins repo:**
  - Pangolin's `ingest` hook reads `ctx.secrets` and checks the `Authorization` bearer. Its manifest needs `"authorization": true, "host": ["secrets"]` on the `events` hook, and existing installs must turn event streaming on again so Pangolin gets the new address with its key.
  - `scripts/catalog.ts` should accept the new hook fields.
  - Any Pangolin read view that writes to `ctx.store` while someone has the page open now gets an error and should move that write to a write or job handler.
  - Pangolin's later `containers.deploy` calls to servers it linked before keep working once a deploy has run through this build, which records the binding. Servers linked under an older build need one deploy by an administrator first.
- **Rate limits** key on `platform.ClientAddress`. Done: workstream 5's trusted-proxy handling has landed, so behind a proxy listed under **Trusted proxies** (or `TRUSTED_PROXIES`) hooks are limited per client, not per proxy ([05-auth-limits.md](05-auth-limits.md)).
